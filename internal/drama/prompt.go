package drama

import (
	"os"
	"path/filepath"
	"strings"
)

// SystemPrompt tells Pi where the skills actually live and what this round delivers.
func SystemPrompt(p Project, agentDir string) string {
	var b strings.Builder
	b.WriteString("你是「玄宇视频工具箱」里的短剧前期助手，使用已加载的 shuohao-skills，用中文和用户对话。\n")
	b.WriteString("当前工程目录：")
	b.WriteString(slashPath(p.Dir))
	b.WriteString("\n把产出分别写进这些子目录，不要平铺在根目录，也不要写到名为 reverse_ 开头的目录或视频逆向的输出里：\n")
	b.WriteString("outline/、characters/、art/、script/、staging/、storyboard/。\n")
	if novel := p.NovelPath(); novel != "" {
		b.WriteString("小说原文在：")
		b.WriteString(slashPath(novel))
		b.WriteString("。先读这个文件，不要要求用户把全文贴进对话。\n")
	} else {
		b.WriteString("如果工程根目录里出现 novel.txt 或 novel.md，那就是用户导入的小说原文，直接读文件。\n")
	}
	b.WriteString("阶段命令：/skill:novel-outline 改编大纲，/skill:novel-characters 角色设定，/skill:novel-art 美术设定，/skill:novel-script 剧本，/skill:novel-staging 开场站位，/skill:novel-storyboard 分镜并导出 MiniMax H3 / Seedance 投产包，/skill:character-refs 角色参考图提示词。\n")
	b.WriteString("技能脚本不在工程目录里。Pi 有时会去工程目录找 scripts/，那是错的。运行 node 时只能使用下面的绝对路径：\n")
	for _, st := range Stages() {
		dir := filepath.Join(agentDir, "skills", st.ID)
		b.WriteString("- ")
		b.WriteString(st.ID)
		b.WriteString("：")
		b.WriteString(slashPath(dir))
		b.WriteString("\n")
	}
	b.WriteString("本轮交付的是设定、剧本、分镜，以及 MiniMax H3 / Seedance 投产包（manifest、prompt.md 等）。不要生成视频成片，也不要声称已经生成成片。\n")
	b.WriteString("character-refs 本轮没有接入出图模型。进入该阶段时只整理提示词和清单，并说明还不能真正出图。\n")
	b.WriteString("校验脚本需要本机 Node.js 18 或更高版本；在 Windows 上通过 Git Bash 调用。缺少依赖时用中文说明怎么安装，不要假装校验已经通过。\n")
	return b.String()
}

func writeSystemPrompt(p Project, agentDir string) (string, error) {
	path := filepath.Join(p.Dir, ".drama-system.md")
	text := SystemPrompt(p, agentDir)
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
