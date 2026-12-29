package main

import "testing"

// 清单解析｜稳定版、预发布版与无效输入｜保留原版本或拒绝构建。
func TestVersion(t *testing.T) {
	for input, want := range map[string]string{
		`{"version":"0.7.0"}`:          "0.7.0",
		`{"version":"1.2.3-rc.1+abc"}`: "1.2.3-rc.1+abc",
		`{}`:                           "", `{"version":`: "", `{"version":"1.2.3 -X bad"}`: "",
	} {
		got, err := version([]byte(input))
		if got != want || (err != nil) != (want == "") {
			t.Errorf("%s: got %q, %v", input, got, err)
		}
	}
}
