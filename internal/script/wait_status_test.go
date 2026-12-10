package script

import (
	"strings"
	"testing"
	"time"
)

func TestFormatWaitStatusPhases(t *testing.T) {
	wait := 6*time.Minute + 4*time.Second

	reading := FormatWaitStatus(wait, WaitReading, "")
	if reading != "正在读取片源，已等待 6 分 4 秒" {
		t.Fatalf("reading: %q", reading)
	}

	dialing := FormatWaitStatus(wait, WaitDialing, "")
	if dialing != "正在建立连接，已等待 6 分 4 秒" {
		t.Fatalf("dialing: %q", dialing)
	}
	if strings.Contains(dialing, "正在连接") || strings.Contains(dialing, "出字") {
		t.Fatalf("dialing still sounds like the model wait: %q", dialing)
	}

	model := FormatWaitStatus(wait, WaitModel, "  ")
	want := "请求已发出，正在等模型出字，已等待 6 分 4 秒。开始出字后会自动延长等待"
	if model != want {
		t.Fatalf("model wait: %q", model)
	}
	if strings.Contains(model, "正在连接") {
		t.Fatalf("model wait still says connecting: %q", model)
	}

	// The old phase string must not be what this helper emits for an empty reply.
	legacy := FormatWaitStatus(wait, "正在连接大模型，", "")
	if strings.Contains(legacy, "开始出字后会自动延长等待") {
		t.Fatalf("legacy connecting phase still promises output: %q", legacy)
	}
}

func TestFormatWaitStatusAfterText(t *testing.T) {
	got := FormatWaitStatus(5*time.Second, WaitModel, "你好")
	want := "正在生成脚本… 已等待 5 秒，已收到 2 字：你好"
	if got != want {
		t.Fatalf("got %q", got)
	}

	long := strings.Repeat("字", 50)
	got = FormatWaitStatus(time.Second, WaitModel, long)
	if !strings.Contains(got, "已收到 50 字") || !strings.HasPrefix(got, "正在生成脚本…") {
		t.Fatalf("long: %q", got)
	}
	if strings.Contains(got, "正在连接") {
		t.Fatalf("text phase says connecting: %q", got)
	}
}
