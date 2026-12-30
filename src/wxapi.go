// 微信 iLink 兼容层。只实现登录、私聊文本和更新游标，凭据不得写入日志。
package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

const wxBase = "https://ilinkai.weixin.qq.com"

type wxSession struct {
	Base, Token, Bot, Owner, Context, Cursor string
	Seen                                     []string
}
type wxMessage struct {
	From    string          `json:"from_user_id"`
	To      string          `json:"to_user_id"`
	Group   string          `json:"group_id"`
	Context string          `json:"context_token"`
	ID      json.RawMessage `json:"message_id"`
	Time    int64           `json:"create_time_ms"`
	Kind    int             `json:"message_type"`
	Items   []struct {
		Type int `json:"type"`
		Text struct {
			Text string `json:"text"`
		} `json:"text_item"`
	} `json:"item_list"`
}
type wxResponse struct {
	Ret      *int            `json:"ret"`
	Code     int             `json:"errcode"`
	QR       string          `json:"qrcode"`
	Link     string          `json:"qrcode_img_content"`
	Status   string          `json:"status"`
	Token    string          `json:"bot_token"`
	Bot      string          `json:"ilink_bot_id"`
	Owner    string          `json:"ilink_user_id"`
	Redirect string          `json:"redirect_host"`
	Base     string          `json:"baseurl"`
	Cursor   string          `json:"get_updates_buf"`
	Messages []wxMessage     `json:"msgs"`
	ID       json.RawMessage `json:"message_id"`
}

func wxOrigin(base string) bool {
	u, err := url.Parse(base)
	return err == nil && u.Scheme == "https" && u.User == nil && strings.HasSuffix(u.Host, ".weixin.qq.com") && (u.Path == "" || u.Path == "/") && u.RawQuery == "" && u.Fragment == ""
}
func wxRandom(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func (s wxSession) call(ctx context.Context, transport http.RoundTripper, endpoint string, body map[string]any) (wxResponse, error) {
	var out wxResponse
	if !wxOrigin(s.Base) {
		return out, fmt.Errorf("拒绝非微信服务地址")
	}
	method := http.MethodGet
	var payload []byte
	if body != nil {
		method = http.MethodPost
		if s.Token != "" {
			body["base_info"] = map[string]string{"bot_agent": "AutoLoop/" + driverVersion, "channel_version": driverVersion}
		}
		var err error
		payload, err = json.Marshal(body)
		if err != nil {
			return out, fmt.Errorf("微信请求编码失败")
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(s.Base, "/")+"/ilink/bot/"+endpoint, bytes.NewReader(payload))
	if err != nil {
		return out, fmt.Errorf("微信请求地址无效")
	}
	req.Header.Set("iLink-App-Id", "bot")
	req.Header.Set("iLink-App-ClientVersion", "196864") // iLink 3.1.0 协议版本
	if body != nil {
		var raw [4]byte
		if _, err := rand.Read(raw[:]); err != nil {
			return out, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("AuthorizationType", "ilink_bot_token")
		req.Header.Set("X-WECHAT-UIN", base64.StdEncoding.EncodeToString([]byte(strconv.FormatUint(uint64(binary.BigEndian.Uint32(raw[:])), 10))))
	}
	if s.Token != "" {
		req.Header.Set("Authorization", "Bearer "+s.Token)
	}
	client := http.Client{Transport: transport, Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return out, fmt.Errorf("微信 iLink 连接失败或超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return out, fmt.Errorf("微信 HTTP %d", resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil || json.Unmarshal(data, &out) != nil {
		return out, fmt.Errorf("微信响应格式异常")
	}
	if out.Code != 0 || out.Ret != nil && *out.Ret != 0 {
		code := out.Code
		if code == 0 {
			code = *out.Ret
		}
		if code == -14 {
			return out, errWXExpired
		}
		return out, fmt.Errorf("微信 iLink 错误 %d，请检查会话与额度", code)
	}
	return out, nil
}

var errWXExpired = fmt.Errorf("微信登录已失效，请重新 wx login")

func (s wxSession) send(ctx context.Context, transport http.RoundTripper, text string) error {
	if s.Context == "" || s.Owner == "" || s.Token == "" {
		return fmt.Errorf("缺少微信私聊上下文，请开启 wx listen 并发送「列表」")
	}
	id, err := wxRandom(12)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	result, err := s.call(ctx, transport, "sendmessage", map[string]any{"msg": map[string]any{
		"from_user_id": "", "to_user_id": s.Owner, "client_id": "autoloop-" + id, "message_type": 2, "message_state": 2,
		"context_token": s.Context, "item_list": []any{map[string]any{"type": 1, "text_item": map[string]string{"text": text}}},
	}})
	if err != nil {
		return err
	}
	if result.Ret == nil && (len(result.ID) == 0 || string(result.ID) == "null") {
		return fmt.Errorf("微信未返回发送结果")
	}
	return nil
}

func wxDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".autoloop", "wxbot"), nil
}
func wxWrite(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".wx-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
func (s wxSession) save(dir string) error {
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return wxWrite(dir, "session.json", data)
}
func wxLoad(dir string) (wxSession, error) {
	var s wxSession
	data, err := os.ReadFile(filepath.Join(dir, "session.json"))
	if err != nil || json.Unmarshal(data, &s) != nil || !wxOrigin(s.Base) || s.Token == "" || s.Owner == "" || s.Bot == "" || s.Context == "" {
		return wxSession{}, fmt.Errorf("微信尚未绑定或凭据无效，请先执行 wx login")
	}
	return s, nil
}
