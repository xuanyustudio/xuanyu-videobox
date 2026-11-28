package drama

import (
	"strings"
	"testing"
)

func TestBuildArgsLoadsShuohaoNotReverse(t *testing.T) {
	args := buildArgs(runArgs{
		Model:       "demo-chat",
		SessionDir:  `C:\Narrato\drama\渡口\pi-session`,
		SessionFile: `C:\Narrato\drama\渡口\pi-session\sess.jsonl`,
		PromptFile:  `C:\Narrato\drama\渡口\.drama-system.md`,
		Skills: []string{
			`C:\AppData\Narrato\pi-agent\skills\novel-outline`,
			`C:\AppData\Narrato\pi-agent\skills\novel-storyboard`,
		},
		Name: "渡口",
	})
	joined := strings.Join(args, "\n")
	for _, want := range []string{
		"--mode\nrpc",
		"--provider\n" + TextProviderID,
		"--model\ndemo-chat",
		"--no-skills",
		"--skill\nC:\\AppData\\Narrato\\pi-agent\\skills\\novel-outline",
		"--session\n",
		"--append-system-prompt",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "video-reverse") || strings.Contains(joined, "--no-session") || strings.Contains(joined, "sk-") {
		t.Fatal(joined)
	}
}
