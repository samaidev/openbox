package ui

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/test"
	"fyne.io/fyne/v2/widget"

	"github.com/samaidev/openbox/internal/i18n"
)

// newHarness 构造最小可运行的 App：真实控件 + 空窗口，足以跑通
// doCompress → runCompress 的无头链路（Fyne test 驱动，无需显示）。
func newHarness(t *testing.T) *App {
	t.Helper()
	test.NewApp()
	a := &App{selectedIdx: -1}
	a.compressBtn = widget.NewButton("c", nil)
	a.extractBtn = widget.NewButton("e", nil)
	a.extractHereBtn = widget.NewButton("eh", nil)
	a.extractSelBtn = widget.NewButton("es", nil)
	a.deleteBtn = widget.NewButton("d", nil)
	a.addBtn = widget.NewButton("a", nil)
	a.findBtn = widget.NewButton("f", nil)
	a.statusLbl = widget.NewLabel("")
	a.progress = widget.NewProgressBar()
	a.logView = widget.NewMultiLineEntry()
	a.formatSel = widget.NewSelect([]string{"zip", "tar", "tar.gz", "7z"}, func(s string) {
		// 与 buildCompressTab 相同的跟随逻辑：自动填过的目标随格式换扩展名
		if a.targetAuto && len(a.srcItems) > 0 {
			a.targetPath.SetText(a.defaultTargetFor(a.srcItems[0]))
			a.targetAuto = true
		}
	})
	a.formatSel.SetSelected("zip")
	a.levelSel = widget.NewSelect([]string{i18n.T(i18n.LevelNormal)}, nil)
	a.levelSel.SetSelected(i18n.T(i18n.LevelNormal))
	a.pwEntry = widget.NewEntry()
	a.volEntry = widget.NewEntry()
	a.targetPath = widget.NewEntry()
	a.targetPath.OnChanged = func(string) { a.targetAuto = false }
	a.backgroundBtn = widget.NewButton("bg", nil)
	a.srcList = widget.NewList(func() int { return 0 }, nil, nil)
	a.openAfter = widget.NewCheck("", nil)
	a.cancelBtn = widget.NewButton("cancel", nil)
	a.contentSelIdx = -1
	a.win = test.NewWindow(widget.NewLabel("harness"))
	return a
}

func TestFormatExt(t *testing.T) {
	cases := map[string]string{
		"zip": ".zip", "tar": ".tar", "tar.gz": ".tar.gz", "7z": ".7z", "": ".zip", "bogus": ".zip",
	}
	for in, want := range cases {
		if got := formatExt(in); got != want {
			t.Errorf("formatExt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStripArchiveExt(t *testing.T) {
	cases := map[string]string{
		"report.txt":          "report",
		"report.zip":          "report",
		"archive.tar.gz":      "archive",
		"x.TAR.GZ":            "x",
		"backup.7z":           "backup",
		"weird.tar":           "weird",
		".zip":                ".zip", // 仅后缀的怪名不动
		"nodot":               "nodot",
	}
	for in, want := range cases {
		if got := stripArchiveExt(in); got != want {
			t.Errorf("stripArchiveExt(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestPrefillTarget(t *testing.T) {
	a := newHarness(t)

	// 文件源：同目录、去旧后缀、加当前格式扩展名
	a.prefillTarget("/tmp/obtest/report.txt")
	if got := a.targetPath.Text; got != "/tmp/obtest/report.zip" {
		t.Fatalf("file source prefill = %q, want /tmp/obtest/report.zip", got)
	}

	// 格式切换 → 自动目标跟随换扩展名（真实场景里 srcItems 来自添加文件）
	a.srcItems = []string{"/tmp/obtest/report.txt"}
	a.formatSel.SetSelected("tar.gz")
	if got := a.targetPath.Text; got != "/tmp/obtest/report.tar.gz" {
		t.Fatalf("after format switch = %q, want /tmp/obtest/report.tar.gz", got)
	}

	// 用户手动编辑目标 → 停止自动跟随
	a.targetPath.SetText("/tmp/mine.7z")
	a.formatSel.SetSelected("zip")
	if got := a.targetPath.Text; got != "/tmp/mine.7z" {
		t.Fatalf("manual target was overwritten: %q", got)
	}

	// 已有目标时不覆盖
	a2 := newHarness(t)
	a2.targetPath.SetText("/tmp/chosen.zip")
	a2.prefillTarget("/tmp/obtest/other.txt")
	if a2.targetPath.Text != "/tmp/chosen.zip" {
		t.Fatalf("existing target overwritten: %q", a2.targetPath.Text)
	}

	// 目录源：目录旁生成 目录名.zip
	a3 := newHarness(t)
	a3.prefillTarget("/tmp/obtest/myproject")
	if got := a3.targetPath.Text; got != "/tmp/obtest/myproject.zip" {
		t.Fatalf("dir source prefill = %q, want /tmp/obtest/myproject.zip", got)
	}
}

// TestDoCompressAutoTarget 走真实压缩链路：目标为空点压缩 → 自动填默认路径
// → zip 真正落盘。这是「添加文件后直接点压缩报没有 target」的回归测试。
func TestDoCompressAutoTarget(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(src, []byte("openbox e2e content"), 0o644); err != nil {
		t.Fatal(err)
	}
	a := newHarness(t)
	a.srcItems = []string{src}
	want := filepath.Join(dir, "report.zip")

	a.doCompress() // 目标为空：应自动补默认并直接开始压缩（不弹错误）

	if a.targetPath.Text != want {
		t.Fatalf("target auto-fill = %q, want %q", a.targetPath.Text, want)
	}
	// runCompress 在 goroutine 里跑：轮询等 zip 出现
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(want); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("zip %s was not created within 10s; log=%s", want, a.logView.Text)
}

// TestCompressListFillsWindow 布局回归：压缩页源文件列表必须吃满窗口
// 剩余高度（≥3 行），不能缩回 top 槽的一行高。
func TestCompressListFillsWindow(t *testing.T) {
	test.NewApp()
	a := newHarness(t)
	// 补齐 compressPanel 依赖的标签与按钮
	a.fmtLbl = widget.NewLabel("")
	a.lvlLbl = widget.NewLabel("")
	a.pwLbl = widget.NewLabel("")
	a.volLbl = widget.NewLabel("")
	a.tgtLbl = widget.NewLabel("")
	a.browseOut = widget.NewButton("browse", nil)
	a.removeSel = widget.NewButton("rm", nil)
	a.clearAll = widget.NewButton("clear", nil)
	a.addFile = widget.NewButton("add", nil)
	a.addFolder = widget.NewButton("addDir", nil)

	panel := a.compressPanel()
	w := test.NewWindow(panel)
	w.Resize(fyne.NewSize(920, 640))

	// 3 行列表（行高≈36+padding）至少 120px；正常应为 300px+
	h := a.srcList.Size().Height
	if h < 120 {
		t.Fatalf("srcList height = %.0fpx (< 120px), panel must give the list the remaining space", h)
	}
}
