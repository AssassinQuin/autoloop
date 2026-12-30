package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// wx login 和 wx listen 是每个系统用户共享的唯一收件端。项目进程不轮询微信。
func cmdWX(args []string) error {
	if len(args) != 1 || (args[0] != "login" && args[0] != "listen" && args[0] != "status") {
		return fmt.Errorf("usage: wx login|listen|status")
	}
	dir, err := wxDir()
	if err != nil {
		return err
	}
	if args[0] == "status" {
		if _, err := wxLoad(dir); err != nil {
			return err
		}
		msg, _ := wxListenerStatus(dir)
		fmt.Println("已保存本机微信绑定。" + msg)
		return nil
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	guard, err := lockGuard(filepath.Join(dir, "listen.guard"))
	if err != nil {
		return fmt.Errorf("无法取得微信收件锁，请检查是否已有 wx login 或 wx listen 在运行：%w", err)
	}
	defer guard.Close()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if args[0] == "login" {
		return wxLogin(ctx, dir, nil)
	}
	s, err := wxLoad(dir)
	if err != nil {
		return err
	}
	fmt.Println("微信监听已启动。私聊发送「列表」「状态 运行编号」「停止 运行编号」。Ctrl+C 结束监听，不停止任务。")
	return s.listen(ctx, dir, nil, "")
}

func wxLogin(ctx context.Context, dir string, tr http.RoundTripper) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	s := wxSession{Base: wxBase}
	qr, err := s.call(ctx, tr, "get_bot_qrcode?bot_type=3", map[string]any{"local_token_list": []string{}})
	if err != nil {
		return err
	}
	if qr.QR == "" || qr.Link == "" {
		return fmt.Errorf("微信未返回绑定二维码")
	}
	img, err := wxQRCode(qr.Link)
	if err != nil {
		return err
	}
	if err = writePrivateFile(dir, "login.png", img); err != nil {
		return err
	}
	path := filepath.Join(dir, "login.png")
	defer os.Remove(path)
	fmt.Printf("用本人微信扫描此本地图片并确认。不要分享二维码：%s\n", path)
	input := bufio.NewScanner(os.Stdin)
	pin := ""
	for ctx.Err() == nil {
		endpoint := "get_qrcode_status?qrcode=" + url.QueryEscape(qr.QR)
		if pin != "" {
			endpoint += "&verify_code=" + url.QueryEscape(pin)
			pin = ""
		}
		result, err := s.call(ctx, tr, endpoint, nil)
		if err != nil {
			return err
		}
		switch result.Status {
		case "wait", "scaned":
		case "scaned_but_redirect":
			base := "https://" + result.Redirect
			if !wxOrigin(base) {
				return fmt.Errorf("微信返回未知重定向地址")
			}
			s.Base = base
		case "need_verifycode", "confirmed_but_need_verifycode":
			fmt.Println("请在本机输入手机微信显示的配对数字，不要发给其他人：")
			if !input.Scan() || !regexp.MustCompile(`^[0-9]{4,10}$`).MatchString(input.Text()) {
				return fmt.Errorf("配对数字无效")
			}
			pin = input.Text()
		case "confirmed":
			if result.Base != "" {
				s.Base = result.Base
			}
			if !wxOrigin(s.Base) || result.Bot == "" || result.Token == "" || result.Owner == "" {
				return fmt.Errorf("无法验证微信绑定人或服务地址")
			}
			if old, err := wxLoad(dir); err == nil && old.Owner != result.Owner {
				return fmt.Errorf("扫码账号与本机绑定不一致，已拒绝覆盖，请使用原微信账号")
			}
			s.Bot, s.Token, s.Owner = result.Bot, result.Token, result.Owner
			code, err := wxRandom(4)
			if err != nil {
				return err
			}
			fmt.Printf("请用刚才扫码的微信，在微信 ClawBot 私聊中发送：绑定 %s\n", code)
			return s.listen(ctx, dir, tr, "绑定 "+code)
		case "expired":
			return fmt.Errorf("二维码已过期，请重新 wx login")
		case "binded_redirect":
			return fmt.Errorf("微信提示已有绑定，请核对 wx status 和手机端绑定")
		default:
			return fmt.Errorf("微信未完成授权，请核对手机安全提示后重新 wx login")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}

func (s *wxSession) receive(m wxMessage, now time.Time) (string, bool) {
	age := now.Sub(time.UnixMilli(m.Time))
	if m.Kind != 1 || m.From != s.Owner || m.From == "" || m.Group != "" || m.To != "" && m.To != s.Bot || m.Context == "" || age < -30*time.Second || age > 2*time.Minute || len(m.Items) != 1 || m.Items[0].Type != 1 {
		return "", false
	}
	id := strings.Trim(string(m.ID), "\"")
	if id == "" || id == "null" || id == "0" {
		return "", false
	}
	for _, seen := range s.Seen {
		if seen == id {
			return "", false
		}
	}
	s.Seen = append(s.Seen, id)
	if len(s.Seen) > 128 {
		s.Seen = s.Seen[len(s.Seen)-128:]
	}
	s.Context = m.Context
	return strings.TrimSpace(m.Items[0].Text.Text), true
}

func (s *wxSession) listen(ctx context.Context, dir string, tr http.RoundTripper, pair string) error {
	if pair == "" {
		wxMark(dir, "starting")
		defer wxMark(dir, "stopped")
	}
	for ctx.Err() == nil {
		result, err := s.call(ctx, tr, "getupdates", map[string]any{"get_updates_buf": s.Cursor})
		if err != nil {
			if ctx.Err() != nil {
				break
			}
			if errors.Is(err, errWXExpired) {
				return err
			}
			if pair == "" {
				wxMark(dir, "retrying")
			}
			fmt.Fprintln(os.Stderr, err, "，5 秒后重试")
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
			continue
		}
		if pair == "" {
			wxMark(dir, "ready")
		}
		changed := result.Cursor != "" && result.Cursor != s.Cursor
		for _, m := range result.Messages {
			text, ok := s.receive(m, time.Now())
			if !ok {
				continue
			}
			if pair != "" {
				if text != pair {
					continue
				}
				s.Cursor = result.Cursor
				if err := s.save(dir); err != nil {
					return err
				}
				fmt.Println("微信绑定成功。执行 wx listen 开启查询和停止请求。")
				return nil
			}
			// 先持久化已处理编号。即使收件进程重启，也不能再次执行同一条命令。
			if err := s.save(dir); err != nil {
				return err
			}
			answer, err := wxCommand(dir, text, m.Time)
			if err != nil {
				fmt.Fprintln(os.Stderr, "处理微信请求失败：", err)
				answer = "处理请求失败，请检查本机监听日志。"
			}
			if err := s.send(ctx, tr, answer); err != nil {
				fmt.Fprintln(os.Stderr, "微信回复失败：", err)
			} else {
				fmt.Println("微信私聊请求已处理，回复已受理。")
			}
		}
		if changed {
			s.Cursor = result.Cursor
			if pair == "" {
				if err := s.save(dir); err != nil {
					return err
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(500 * time.Millisecond):
		}
	}
	if pair != "" {
		return fmt.Errorf("微信绑定未完成，请重新 wx login")
	}
	return nil
}
