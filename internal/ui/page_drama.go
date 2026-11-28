//go:build fyne_gui

package ui

import (
	"context"
	"strings"
	"sync"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/widget"

	"github.com/narratoai/narrato-go/internal/drama"
	"github.com/narratoai/narrato-go/internal/reverse"
)

func newDramaPage(state *AppState) fyne.CanvasObject {
	root := drama.DefaultWorkRoot()
	var (
		mu       sync.Mutex
		sess     *drama.Session
		projects []drama.Project
		current  drama.Project
		hasProj  bool
		busyUI   bool
		labs     []*widget.Label
	)

	status := widget.NewLabel("正在检查 Pi、Node 和短剧技能…")
	status.Wrapping = fyne.TextWrapWord

	deps := widget.NewLabel("")
	deps.Wrapping = fyne.TextWrapWord
	deps.Importance = widget.LowImportance

	intro := widget.NewLabel("用已安装的 Pi Agent 加载 shuohao-skills，按阶段把小说做成改编大纲、角色、美术、剧本、开场站位和分镜，并导出 MiniMax H3 / Seedance 投产包。这里的产出是设定和投产包，不是成片。本轮不接完整出图流水线，角色参考图只整理提示词。文本模型用「设置」里的 OpenAI 兼容接口，和视频逆向的视觉模型互不覆盖。")
	intro.Wrapping = fyne.TextWrapWord
	intro.Importance = widget.LowImportance

	nameEntry := widget.NewEntry()
	nameEntry.SetPlaceHolder("工程名，例如：渡口")

	input := widget.NewMultiLineEntry()
	input.SetPlaceHolder("输入消息。也可以直接发 /skill:novel-outline 进入某一阶段。")
	input.Wrapping = fyne.TextWrapWord
	input.SetMinRowsVisible(3)

	msgBox := container.NewVBox()
	var scroll *container.Scroll

	projSelect := widget.NewSelect([]string{}, nil)
	projSelect.PlaceHolder = "打开已有工程"

	var (
		sendBtn    *widget.Button
		stopBtn    *widget.Button
		connectBtn *widget.Button
		newBtn     *widget.Button
		stageBtns  []*widget.Button
	)

	setBusy := func(v bool) {
		busyUI = v
		if v {
			sendBtn.Disable()
			newBtn.Disable()
			connectBtn.Disable()
			for _, b := range stageBtns {
				b.Disable()
			}
			stopBtn.Enable()
		} else {
			sendBtn.Enable()
			newBtn.Enable()
			connectBtn.Enable()
			for _, b := range stageBtns {
				b.Enable()
			}
			stopBtn.Disable()
		}
	}

	render := func(snap drama.Snapshot) {
		if len(snap.Messages) < len(labs) {
			msgBox.Objects = nil
			labs = nil
		}
		for i, m := range snap.Messages {
			text := formatDramaMessage(m)
			if i < len(labs) {
				if labs[i].Text != text {
					labs[i].SetText(text)
				}
				continue
			}
			lab := widget.NewLabel(text)
			lab.Wrapping = fyne.TextWrapWord
			labs = append(labs, lab)
			msgBox.Add(lab)
		}
		msgBox.Refresh()
		scroll.ScrollToBottom()
		if snap.Status != "" {
			status.SetText(snap.Status)
		}
		streaming := snap.Busy && !snap.Closed
		if streaming != busyUI && (streaming || snap.Closed || !snap.Busy) {
			setBusy(streaming)
		}
	}

	refreshDeps := func() {
		go func() {
			pi := reverse.Probe(context.Background())
			rep := drama.ProbeDeps(context.Background(), reverse.DataDir(), pi.Message, pi.Installed)
			fyne.Do(func() {
				deps.SetText(strings.Join(rep.Lines(), "\n"))
				if rep.HasProblems() {
					deps.Importance = widget.WarningImportance
				} else {
					deps.Importance = widget.LowImportance
				}
				deps.Refresh()
			})
		}()
	}

	refreshProjects := func() {
		list, err := drama.ListProjects(root)
		if err != nil {
			status.SetText("读取工程失败：" + err.Error())
			return
		}
		projects = list
		labels := make([]string, len(list))
		for i, p := range list {
			labels[i] = p.Label()
		}
		projSelect.Options = labels
		projSelect.Refresh()
	}

	closeSess := func() {
		mu.Lock()
		old := sess
		sess = nil
		mu.Unlock()
		if old != nil {
			old.Close()
		}
	}

	state.AddCloser(func() { closeSess() })

	connect := func(p drama.Project) {
		remember := func() {
			if p.Dir == "" {
				return
			}
			mu.Lock()
			current = p
			hasProj = true
			mu.Unlock()
		}
		if _, _, _, err := drama.TextModel(state.Cfg); err != nil {
			remember()
			status.SetText(err.Error() + "\n工程目录已保留，可以先点「放入小说」。")
			refreshProjects()
			return
		}
		mu.Lock()
		if busyUI {
			mu.Unlock()
			return
		}
		setBusy(true)
		mu.Unlock()
		status.SetText("正在打开「" + p.Name + "」…")
		go func() {
			fail := func(msg string) {
				fyne.Do(func() {
					remember()
					mu.Lock()
					setBusy(false)
					mu.Unlock()
					status.SetText(msg + "\n工程目录已保留，可以先点「放入小说」。")
					refreshProjects()
				})
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			pi := reverse.Probe(ctx)
			if !pi.Installed {
				statusUpdate := func(msg string) {
					fyne.Do(func() { status.SetText(msg) })
				}
				if err := reverse.Install(ctx, statusUpdate); err != nil {
					fail("安装 Pi 失败：" + err.Error())
					return
				}
			}
			if !drama.SkillsReady(reverse.DataDir()) {
				if err := drama.Install(ctx, drama.InstallOptions{
					AgentDir: reverse.DataDir(),
					Log: func(msg string) {
						fyne.Do(func() { status.SetText(msg) })
					},
				}); err != nil {
					fail(err.Error())
					return
				}
			}
			bctx, bcancel := context.WithTimeout(context.Background(), 40*time.Second)
			defer bcancel()
			next, err := drama.Open(bctx, drama.OpenOptions{
				Config:   state.Cfg,
				Project:  p,
				AgentDir: reverse.DataDir(),
			})
			if err != nil {
				fail(err.Error())
				refreshDeps()
				return
			}
			next.Subscribe(func() {
				snap := next.Snapshot()
				fyne.Do(func() {
					mu.Lock()
					cur := sess
					mu.Unlock()
					if cur != next {
						return
					}
					render(snap)
				})
			})
			fyne.Do(func() {
				mu.Lock()
				old := sess
				sess = next
				current = p
				hasProj = true
				setBusy(next.Snapshot().Busy)
				mu.Unlock()
				render(next.Snapshot())
				status.SetText("已打开「" + p.Name + "」。目录：" + p.Dir)
				refreshDeps()
				refreshProjects()
				if old != nil && old != next {
					go old.Close()
				}
			})
		}()
	}

	sendText := func(text string) {
		text = strings.TrimSpace(text)
		if text == "" {
			status.SetText("请输入内容，或点一个阶段")
			return
		}
		mu.Lock()
		s := sess
		mu.Unlock()
		if s == nil {
			status.SetText("请先新建或打开一个短剧工程")
			return
		}
		if err := s.Send(text); err != nil {
			status.SetText(err.Error())
			return
		}
		input.SetText("")
	}

	newBtn = widget.NewButton("新建并开始", func() {
		p, err := drama.CreateProject(root, nameEntry.Text)
		if err != nil {
			status.SetText(err.Error())
			return
		}
		nameEntry.SetText("")
		connect(p)
	})
	newBtn.Importance = widget.HighImportance

	connectBtn = widget.NewButton("继续这个工程", func() {
		label := projSelect.Selected
		if label == "" {
			status.SetText("请先在列表里选一个工程")
			return
		}
		for _, p := range projects {
			if p.Label() == label {
				connect(p)
				return
			}
		}
		status.SetText("没有找到这个工程，请点刷新")
	})

	refreshBtn := widget.NewButton("刷新列表", func() {
		refreshProjects()
		refreshDeps()
	})

	openDirBtn := widget.NewButton("打开目录", func() {
		mu.Lock()
		dir := ""
		if hasProj {
			dir = current.Dir
		}
		mu.Unlock()
		if dir == "" {
			dir = root
		}
		openExplorerOrFile(dir)
	})

	importBtn := widget.NewButton("放入小说", func() {
		path, err := pickNovelFile()
		if err != nil {
			status.SetText("选择小说失败：" + err.Error())
			return
		}
		if path == "" {
			return
		}
		mu.Lock()
		if !hasProj {
			mu.Unlock()
			status.SetText("请先新建或打开工程，再放入小说")
			return
		}
		p := current
		s := sess
		mu.Unlock()
		if err := drama.ImportNovel(&p, path); err != nil {
			status.SetText(err.Error())
			return
		}
		mu.Lock()
		current = p
		mu.Unlock()
		status.SetText("已放入 " + p.Novel + "。打开会话后点「改编大纲」，助手会去读这个文件。")
		if s != nil {
			_ = s.Send("小说原文已放在工程目录的 " + p.Novel + "。请阅读该文件，不要要求把全文贴进对话。")
		}
	})

	sendBtn = widget.NewButton("发送", func() { sendText(input.Text) })
	sendBtn.Importance = widget.HighImportance
	stopBtn = widget.NewButton("停止", func() {
		mu.Lock()
		s := sess
		mu.Unlock()
		if s == nil {
			return
		}
		if err := s.Abort(); err != nil {
			status.SetText(err.Error())
		}
	})
	stopBtn.Disable()

	installSkillBtn := widget.NewButton("安装技能", func() {
		status.SetText("正在安装短剧技能…")
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancel()
			err := drama.Install(ctx, drama.InstallOptions{
				AgentDir: reverse.DataDir(),
				Force:    true,
				Log: func(msg string) {
					fyne.Do(func() { status.SetText(msg) })
				},
			})
			fyne.Do(func() {
				if err != nil {
					status.SetText(err.Error())
				} else {
					status.SetText("短剧技能已安装。视频逆向的技能没有被覆盖。")
				}
				refreshDeps()
			})
		}()
	})

	installPiBtn := widget.NewButton("安装 Pi", func() {
		status.SetText("正在安装 Pi Agent…")
		go func() {
			err := reverse.Install(context.Background(), func(msg string) {
				fyne.Do(func() { status.SetText(msg) })
			})
			fyne.Do(func() {
				if err != nil {
					status.SetText(err.Error())
				} else {
					status.SetText("Pi Agent 已安装到当前用户目录。")
				}
				refreshDeps()
			})
		}()
	})

	for _, st := range drama.Stages() {
		stage := st
		btn := widget.NewButton(stage.Title, func() {
			cmd, err := drama.StageCommand(stage.ID, input.Text)
			if err != nil {
				status.SetText(err.Error())
				return
			}
			sendText(cmd)
		})
		stageBtns = append(stageBtns, btn)
	}

	where := widget.NewLabel("工程保存在 " + root + "，和视频旁边的 reverse_ 输出分开。同一工程可以再次打开，接着上次的会话聊。技能目录在 Pi 数据目录的 skills 下，不使用 ~/.pi/agent/skills。")
	where.Wrapping = fyne.TextWrapWord
	where.Importance = widget.LowImportance

	stageHint := widget.NewLabel("点阶段会发送 /skill:阶段名。缺 Node.js 18 或 Git Bash 时，对话区上方会写出安装方法，校验不会静默当成通过。")
	stageHint.Wrapping = fyne.TextWrapWord
	stageHint.Importance = widget.LowImportance

	header := container.NewVBox(
		pageTitle("短剧 Agent"),
		intro,
		container.NewGridWithColumns(2, nameEntry, projSelect),
		container.NewGridWithColumns(4, newBtn, connectBtn, refreshBtn, openDirBtn),
		sectionTitle("阶段"),
		container.NewGridWithColumns(4, buttonsToObjects(stageBtns)...),
		stageHint,
	)
	footer := container.NewVBox(
		widget.NewSeparator(),
		input,
		container.NewGridWithColumns(4, sendBtn, stopBtn, importBtn, installSkillBtn),
		installPiBtn,
		status,
	)
	scroll = container.NewVScroll(container.NewVBox(deps, where, widget.NewSeparator(), msgBox))
	scroll.SetMinSize(fyne.NewSize(0, 280))
	refreshDeps()
	refreshProjects()
	return container.NewBorder(header, footer, nil, nil, scroll)
}

func buttonsToObjects(btns []*widget.Button) []fyne.CanvasObject {
	out := make([]fyne.CanvasObject, len(btns))
	for i, b := range btns {
		out[i] = b
	}
	return out
}

func formatDramaMessage(m drama.Message) string {
	switch m.Role {
	case "user":
		return "你\n" + m.Text
	case "assistant":
		return "助手\n" + m.Text
	case "tool":
		return "工具  " + m.Text
	default:
		return "提示  " + m.Text
	}
}
