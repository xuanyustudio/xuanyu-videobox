package script

import (
	"fmt"
	"strings"
	"time"
)

// Status prefixes for the script page. Each one already ends with a comma so
// the clock can be appended directly.
const (
	// WaitReading is shown while source videos and subtitles are being read.
	WaitReading = "正在读取片源，"
	// WaitDialing is shown until the chat request has been written to the connection.
	WaitDialing = "正在建立连接，"
	// WaitModel is shown after the request is sent, until the model emits text.
	WaitModel = "请求已发出，正在等模型出字，"
)

// FormatWaitStatus builds the script-page progress line.
// An empty text means no model output yet. Once text arrives, the line reports
// how many characters have been received.
func FormatWaitStatus(elapsed time.Duration, phase, text string) string {
	if elapsed < 0 {
		elapsed = 0
	}
	clock := fmt.Sprintf("%d 秒", int(elapsed/time.Second))
	if elapsed >= time.Minute {
		clock = fmt.Sprintf("%d 分 %d 秒", int(elapsed/time.Minute), int((elapsed%time.Minute)/time.Second))
	}
	text = strings.TrimSpace(text)
	if text == "" {
		extra := ""
		if phase == WaitModel {
			extra = "。开始出字后会自动延长等待"
		}
		return phase + "已等待 " + clock + extra
	}
	r := []rune(text)
	n := len(r)
	tail := text
	if n > 42 {
		tail = "…" + string(r[n-42:])
	}
	tail = strings.Join(strings.Fields(tail), " ")
	return fmt.Sprintf("正在生成脚本… 已等待 %s，已收到 %d 字：%s", clock, n, tail)
}
