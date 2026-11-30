package main

import (
	"fmt"
	"image"
	"math"
	"path/filepath"
	"strings"
	"time"

	"github.com/nsgo-dev/nsgo"
	"github.com/nsgo-dev/nsgo/base"
	"github.com/nsgo-dev/nsgo/core"
	"github.com/nsgo-dev/nsgo/desktop"
	"github.com/nsgo-dev/nsgo/icons/lucide"
	"github.com/nsgo-dev/nsgo/ui"
)

func main() {
	s := newSession()
	defer s.Close()
	nsgo.Run(func(cx *core.Scope) core.Node { return studio(cx, s) },
		nsgo.WindowSize(1040, 720),
		nsgo.WindowConstraints(core.WindowConstraints{MinWidth: 660, MinHeight: 480}),
		nsgo.Appearance(core.AppearanceDark))
}

func clockText(seconds float64) string {
	if seconds < 0 {
		return "—"
	}
	n := int(seconds)
	if n >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", n/3600, n/60%60, n%60)
	}
	return fmt.Sprintf("%02d:%02d", n/60, n%60)
}

type recordingSession interface {
	Changes() <-chan struct{}
	State() desktopState
	Frame(after uint64) ([]byte, int, int, int, uint64)
	Open(path string) error
	Control(action string, value float64) error
	Export(path string, fps int, preset string) error
	CancelExport()
}

func studio(cx *core.Scope, s recordingSession) core.Node {
	state := core.NewSignal(cx, s.State())
	errText := core.NewSignal(cx, "")
	exportOpen := core.NewSignal(cx, false)
	destination := core.NewSignal(cx, "")
	fps := core.NewSignal(cx, 30)
	preset := core.NewSignal(cx, "veryfast")
	scrub := core.NewSignal(cx, -1.0)
	frame := core.NewSignal(cx, (*image.RGBA)(nil))
	var sequence uint64

	refresh := func() {
		st := s.State()
		st.Position = math.Floor(st.Position*10) / 10
		state.Set(st)
		if pixels, w, h, stride, next := s.Frame(sequence); pixels != nil {
			sequence = next
			frame.Set(&image.RGBA{Pix: pixels, Stride: stride, Rect: image.Rect(0, 0, w, h)})
		}
	}

	// Wait for a worker update, then present its latest frame at the next
	// display refresh. At most one GUI callback and one wakeup are pending.
	// A paused, settled recording does not wake the UI thread.
	ctx, changes := cx.Context(), s.Changes()
	rendered := make(chan struct{}, 1)
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case _, ok := <-changes:
				if !ok {
					return
				}
			}
			cx.Post(func() {
				cx.RequestAnimationFrame(func(time.Time) {
					refresh()
					rendered <- struct{}{}
				})
			})
			select {
			case <-ctx.Done():
				return
			case <-rendered:
			}
		}
	}()
	report := func(err error) {
		if err == nil {
			errText.Set("")
		} else {
			errText.Set(err.Error())
		}
		refresh()
	}
	var stopSeek func() bool
	open := func(path string) {
		if err := s.Open(path); err != nil {
			report(err)
			return
		}
		if stopSeek != nil {
			stopSeek()
		}
		scrub.Set(-1)
		sequence = 0
		frame.Set(nil)
		exportOpen.Set(false)
		destination.Set(path + ".mp4")
		desktop.SetTitle(cx, filepath.Base(path)+" · Guacenc Studio")
		report(nil)
	}
	openPicker := func() {
		if state.Get().Exporting {
			return
		}
		cx.PickFiles(core.PickFilesOptions{Title: "打开 Guacamole 录制", Start: filepath.Dir(state.Get().Path)}, func(files []core.File, err error) {
			if err != nil {
				report(err)
			} else if len(files) != 0 {
				open(files[0].Path)
			}
		})
	}
	desktop.SetTitle(cx, "Guacenc Studio")
	desktop.OnOpenFiles(cx, func(paths []string) {
		if len(paths) > 0 {
			open(paths[0])
		}
	})
	control := func(action string, value float64) {
		report(s.Control(action, value))
	}
	noSource := func() bool { return state.Get().Path == "" }
	toggle := func() {
		if noSource() || exportOpen.Get() {
			return
		}
		if state.Get().Playing {
			control("pause", 0)
		} else {
			control("play", 0)
		}
	}
	seekTo := func(v float64) {
		if stopSeek != nil {
			stopSeek()
		}
		scrub.Set(v)
		// Seeking replays the instruction stream from the beginning. Coalesce
		// pointer motion so a single drag does not start dozens of decoders.
		stopSeek = cx.AfterFunc(120*time.Millisecond, func() {
			scrub.Set(-1)
			control("seek", v)
		})
	}
	beginExport := func() {
		path := strings.TrimSpace(destination.Get())
		if path == "" {
			errText.Set("请选择输出文件路径")
			return
		}
		if !strings.EqualFold(filepath.Ext(path), ".mp4") {
			path += ".mp4"
			destination.Set(path)
		}
		err := s.Export(path, fps.Get(), preset.Get())
		if err == nil {
			exportOpen.Set(false)
		}
		report(err)
	}
	chooseDirectory := func() {
		cx.PickDirectories(core.PickDirectoriesOptions{Title: "选择导出目录", Start: filepath.Dir(destination.Get())}, func(dirs []core.Directory, err error) {
			if err != nil {
				report(err)
			} else if len(dirs) != 0 {
				name := filepath.Base(destination.Get())
				if name == "." || name == string(filepath.Separator) {
					name = filepath.Base(state.Get().Path) + ".mp4"
				}
				destination.Set(filepath.Join(dirs[0].Path, name))
			}
		})
	}
	cx.OnKey("mod+o", openPicker)
	cx.OnKey("space", toggle)
	cx.OnKey("f11", func() { desktop.ToggleFullScreen(cx) })
	cx.OnKey("mod+e", func() {
		if !noSource() && !state.Get().Exporting {
			exportOpen.Set(true)
		}
	})
	refresh()

	row := core.Style{Direction: core.Row, Gap: 12, AlignItems: core.AlignCenter}
	fill := core.Style{FlexGrow: 1, FlexShrink: 1, MinWidth: core.Pt(0)}
	muted := core.RGB(0xAAB7C6)
	text := func(content string) core.Text {
		return core.Text{Content: content, Style: core.Style{FontSize: 13, Color: muted}}
	}
	header := core.View{Style: row.Merge(core.Style{Padding: core.Symmetric(14, 20)}), Children: []core.Node{
		core.Icon{SVG: lucide.MonitorPlay(), Style: core.Style{FontSize: 26, Color: core.RGB(0x75D8C6)}},
		core.Text{Content: "Guacenc Studio", Style: ui.TypeHeading},
		core.Text{ContentFunc: func() string {
			if noSource() {
				return ""
			}
			return filepath.Base(state.Get().Path)
		}, MaxLines: 1, Style: fill.Merge(core.Style{Color: muted})},
		ui.Button{Text: "打开录制", Icon: lucide.FolderOpen, Variant: ui.ButtonSecondary, OnPress: openPicker, Disabled: func() bool { return state.Get().Exporting }, TestID: "open"},
		ui.Button{Text: "导出 MP4", Icon: lucide.Download, Disabled: func() bool { return noSource() || state.Get().Exporting }, OnPress: func() {
			errText.Set("")
			exportOpen.Set(true)
		}, TestID: "export"},
	}}
	viewport := core.View{OnFileDrop: func(uris []string) {
		if len(uris) == 0 || state.Get().Exporting {
			return
		}
		f, err := core.FileFromURL(uris[0])
		if err != nil {
			report(err)
			return
		}
		open(f.Path)
	}, Style: core.Style{FlexGrow: 1, FlexBasis: core.Pt(0), Background: core.RGB(0x0A0D10), AlignItems: core.AlignCenter, JustifyContent: core.JustifyCenter}, Children: []core.Node{
		core.Show{When: func() bool { return frame.Get() != nil }, Then: func(*core.Scope) core.Node {
			return core.Image{TestID: "frame", Label: "录制画面", ResizeMode: core.Contain, Style: core.Style{Width: core.Pct(100), Height: core.Pct(100)},
				SourceFunc: func() core.ImageSource { return core.ImageSource{Pixels: frame.Get(), Version: sequence} }}
		}, Else: func(*core.Scope) core.Node {
			return core.View{Style: core.Style{Gap: 12, AlignItems: core.AlignCenter}, Children: []core.Node{
				core.Icon{SVG: lucide.Film(), Style: core.Style{FontSize: 42, Color: core.RGB(0x83A69C)}},
				core.Text{ContentFunc: func() string {
					if noSource() {
						return "将录制文件拖到这里，或点击「打开录制」"
					}
					if state.Get().Loading {
						return "正在读取录制…"
					}
					return "暂无画面"
				}, Style: core.Style{FontSize: 16, Color: muted}},
			}}
		}},
	}}
	transport := core.View{Style: core.Style{Gap: 8, Padding: core.Symmetric(12, 20)}, Children: []core.Node{
		ui.Slider{Label: "播放进度", TestID: "timeline", MaxFunc: func() float64 { return max(0, state.Get().Duration) },
			Disabled: func() bool { return noSource() || state.Get().Duration <= 0 },
			Value: func() float64 {
				if v := scrub.Get(); v >= 0 {
					return v
				}
				return state.Get().Position
			},
			ValueText: clockText, OnChange: seekTo, Style: core.Style{Width: core.Pct(100)}},
		core.View{Style: row, Children: []core.Node{
			ui.Button{TextFunc: func() string {
				if state.Get().Playing {
					return "暂停"
				}
				return "播放"
			}, Variant: ui.ButtonSecondary, OnPress: toggle, Disabled: noSource, TestID: "play"},
			core.Text{ContentFunc: func() string {
				v := state.Get().Position
				if scrub.Get() >= 0 {
					v = scrub.Get()
				}
				return clockText(v) + "  /  " + clockText(state.Get().Duration)
			}, TestID: "play-time", Style: fill.Merge(core.Style{FontSize: 13, Color: muted})},
			text("倍速"),
			ui.Select[float64]{Label: "播放倍速", TestID: "speed", Value: func() float64 { return state.Get().Speed },
				Disabled: noSource, OnChange: func(v float64) { control("speed", v) }, Style: core.Style{Width: core.Pt(78)},
				Options: []ui.Option[float64]{{Value: 0.25, Label: "0.25×"}, {Value: 0.5, Label: "0.5×"}, {Value: 1, Label: "1×"}, {Value: 2, Label: "2×"}, {Value: 4, Label: "4×"}, {Value: 8, Label: "8×"}, {Value: 16, Label: "16×"}}},
			ui.Button{Icon: lucide.Maximize, Label: "切换全屏", Variant: ui.ButtonGhost, OnPress: func() { desktop.ToggleFullScreen(cx) }},
		}},
	}}
	status := core.Show{When: func() bool {
		st := state.Get()
		return errText.Get() != "" || st.Error != "" || st.ExportStatus != "" || st.Exporting
	}, Then: func(*core.Scope) core.Node {
		return core.View{Style: core.Style{Gap: 8, Padding: core.Symmetric(9, 20), Background: core.RGB(0x1D2732)}, Children: []core.Node{
			core.View{Style: row, Children: []core.Node{
				core.Text{ContentFunc: func() string {
					st := state.Get()
					var messages []string
					if errText.Get() != "" {
						messages = append(messages, errText.Get())
					}
					if st.Error != "" {
						messages = append(messages, st.Error)
					}
					if st.Exporting {
						messages = append(messages, "正在导出 MP4 · "+clockText(st.ExportPosition))
					} else if st.ExportStatus != "" {
						messages = append(messages, st.ExportStatus)
					}
					return strings.Join(messages, "   ·   ")
				}, Style: fill, TestID: "status"},
				core.Show{When: func() bool { return state.Get().Exporting }, Then: func(*core.Scope) core.Node {
					return ui.Button{Text: "取消导出", Variant: ui.ButtonSecondary, OnPress: func() { s.CancelExport(); refresh() }, TestID: "cancel-export"}
				}},
			}},
			core.Show{When: func() bool { return state.Get().Exporting && state.Get().Duration > 0 }, Then: func(*core.Scope) core.Node {
				return ui.Progress{Label: "导出进度", Value: func() float32 {
					st := state.Get()
					if st.Duration <= 0 {
						return 0
					}
					return float32(min(100, 100*st.ExportPosition/st.Duration))
				}}
			}},
		}}
	}}
	dialog := ui.Dialog{Title: "导出 MP4", Open: exportOpen.Get, OnOpenChange: func(on bool, _ base.Reason) { exportOpen.Set(on) },
		Children: []core.Node{
			text("输出文件"),
			core.View{Style: row, Children: []core.Node{
				ui.Input{Value: destination.Get, OnChange: destination.Set, Label: "输出文件路径", Style: fill, TestID: "output"},
				ui.Button{Icon: lucide.FolderOpen, Label: "选择目录", Variant: ui.ButtonSecondary, OnPress: chooseDirectory},
			}},
			text("帧率"),
			ui.Select[int]{Label: "输出帧率", TestID: "fps", Value: fps.Get, OnChange: fps.Set, Options: []ui.Option[int]{{Value: 15, Label: "15 fps"}, {Value: 24, Label: "24 fps"}, {Value: 30, Label: "30 fps"}, {Value: 60, Label: "60 fps"}}},
			text("H.264 编码预设"),
			ui.Select[string]{Label: "编码预设", TestID: "preset", Value: preset.Get, OnChange: preset.Set, Options: []ui.Option[string]{{Value: "ultrafast", Label: "最快 · ultrafast"}, {Value: "veryfast", Label: "快速 · veryfast"}, {Value: "medium", Label: "均衡 · medium"}, {Value: "slow", Label: "高压缩 · slow"}}},
			core.Show{When: func() bool { return errText.Get() != "" }, Then: func(*core.Scope) core.Node {
				return core.Text{ContentFunc: errText.Get, Style: core.Style{Color: core.RGB(0xFFADA6)}}
			}},
		},
		Footer: []core.Node{
			ui.Button{Text: "取消", Variant: ui.ButtonSecondary, OnPress: func() { exportOpen.Set(false) }},
			ui.Button{Text: "开始导出", OnPress: beginExport, TestID: "start-export"},
		}}
	return core.View{Style: core.Style{Height: core.Pct(100), Width: core.Pct(100), Background: core.RGB(0x151C24), Color: core.RGB(0xEDF3F8)}, Children: []core.Node{header, viewport, transport, status, dialog}}
}
