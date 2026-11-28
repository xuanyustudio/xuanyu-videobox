package drama

import "strings"

// Stage is one shuohao-skills production step the chat can enter.
type Stage struct {
	ID          string
	Title       string
	Blurb       string
	PromptsOnly bool // character-refs: no image pipeline in this round
}

// Stages is the install and button order. character-refs is included so the
// skill directory is present, but this round does not generate pictures.
func Stages() []Stage {
	return []Stage{
		{ID: "novel-outline", Title: "改编大纲", Blurb: "把小说收成短剧大纲五件套"},
		{ID: "novel-characters", Title: "角色设定", Blurb: "人物画像、形象与音色提示词"},
		{ID: "novel-art", Title: "美术设定", Blurb: "场景与叙事道具设定"},
		{ID: "novel-script", Title: "剧本", Blurb: "场次、节拍和台词本"},
		{ID: "novel-staging", Title: "开场站位", Blurb: "每场人物的位置和走位句"},
		{ID: "novel-storyboard", Title: "分镜投产", Blurb: "分镜，并导出 MiniMax H3 / Seedance 投产包"},
		{ID: "character-refs", Title: "角色参考图", Blurb: "本轮只整理提示词，不接出图", PromptsOnly: true},
	}
}

// FindStage returns a stage by skill id.
func FindStage(id string) (Stage, bool) {
	for _, st := range Stages() {
		if st.ID == id {
			return st, true
		}
	}
	return Stage{}, false
}

// StageCommand builds the Pi slash command that enters a stage.
// Extra text from the input box is appended; an empty box still sends a Chinese start instruction.
func StageCommand(id, extra string) (string, error) {
	st, ok := FindStage(id)
	if !ok {
		return "", errUnknownStage
	}
	extra = strings.TrimSpace(extra)
	if extra == "" {
		if st.PromptsOnly {
			return "/skill:" + st.ID + " 请用中文开始。本轮没有接入出图模型，只整理提示词和清单，不要声称已经出图或生成成片。缺的参数一次问完。", nil
		}
		return "/skill:" + st.ID + " 请用中文开始这一阶段。缺的参数一次问完。产出写到当前工程对应子目录。不要生成视频成片。", nil
	}
	return "/skill:" + st.ID + " " + extra, nil
}
