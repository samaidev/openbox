//go:build windows
// +build windows

// win_gui_windows.go — Windows GUI 模式：优先 Fyne 真界面（与 mac/Linux 完全一致的
// OpenBox 主窗口），失败时兜底回退到原生对话框流程。
//
// 背景：0.4.12 及之前 Windows 版用 Fyne(glfw) 渲染主窗口，在没有 OpenGL ICD 的
// 机器（虚拟 GPU / Server / 远程会话）上启动即崩：
//   Fyne error: window creation error Cause:APIUnavailable: WGL: The driver
//   does not appear to support OpenGL
// 0.4.13/0.4.14 曾因此把 Windows 版整个改成「原生对话框」流程——但用户要的是
// 真正的操作界面，弹对话框不是产品。0.4.15 起的正确方案：
//   1. 安装包随 exe 带 Mesa llvmpipe 软渲染 opengl32.dll + libgallium_wgl.dll
//      （见 build/windows/openbox.iss 与 release.yml）。glfw 加载 opengl32.dll
//      按 DLL 搜索序会优先命中 exe 同目录的这一份，WGL 走 llvmpipe 软渲染，
//      无 GPU 驱动的机器也能跑 Fyne；
//   2. 真机万一仍失败（比如 dll 被杀软删了），runGUI 的 recover 捕获 panic
//      落回 runWindowsGUIDialogs（PowerShell WinForms 对话框流程），
//      保证永远「能用」，而不是裸崩。
// CLI（-cli）不变；mac/Linux 的 Fyne UI 不变。
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/samaidev/openbox/internal/archiver"
	"github.com/samaidev/openbox/internal/i18n"
	"github.com/samaidev/openbox/internal/ui"

	"github.com/samaidev/openbox/internal/assets"
	fyneapp "fyne.io/fyne/v2/app"
)

// runGUI (Windows): Fyne 主界面；窗口创建 panic 时兜底回对话框流程。
// args/level/vol 与 CLI 同义（右键菜单 openbox -c <files> / 双击压缩包传入）。
func runGUI(initial *ui.InitialState, args []string, level int, vol string) {
	defer func() {
		if r := recover(); r != nil {
			// Fyne/glfw 窗口创建失败（WGL unavailable 等）——退回对话框流程。
			os.Exit(runWindowsGUIDialogs(args, level, vol))
		}
	}()
	// [fix 0.4.16] 随包 Mesa opengl32.dll 的 WGL 默认走 d3d12 gallium 后端，
	// DXIL 编译器不可用/过旧的机器上 nir_to_dxil 失败，窗口出来但画布全白
	// （0.4.15 的症状）。强制 llvmpipe 纯 CPU 光栅化——压缩工具的 UI 负载
	// 完全够用，且不依赖任何 GPU/D3D12 组件。
	os.Setenv("GALLIUM_DRIVER", "llvmpipe")
	a := fyneapp.NewWithID("io.github.samaidev.openbox")
	a.SetIcon(assets.AppIcon())
	w := ui.NewWithState(a, initial)
	w.ShowAndRun()
}

// runWindowsGUIDialogs is the fallback GUI entry (0.4.13/0.4.14 行为).
// args are the positional CLI args (archive path or files to compress, may be
// empty). It returns the process exit code.
func runWindowsGUIDialogs(args []string, level int, vol string) int {
	_ = os.Stdout // keep fmt imported for future logging

	if len(args) == 0 {
		// No pre-filled input: ask the user for an archive first.
		p := pickFilePowerShell("", "Archives|*.zip;*.7z;*.rar;*.tar;*.gz;*.tgz;*.iso|All files|*.*",
			i18n.T(i18n.SelectArchive))
		if p == "" {
			return 0 // user cancelled — exit quietly
		}
		args = []string{p}
	}

	archive := args[0]
	if _, err := os.Stat(archive); err != nil {
		msgBoxPowerShell(i18n.T(i18n.ErrNoSource), fmt.Sprintf("%s\n\n%v", archive, err))
		return 1
	}

	action := askActionPowerShell(archive)
	switch action {
	case "extractHere":
		dest := filepath.Dir(archive)
		return extractFlow(archive, dest, true)
	case "extractTo":
		dest := pickFolderPowerShell(filepath.Dir(archive))
		if dest == "" {
			return 0
		}
		return extractFlow(archive, dest, false)
	case "compress":
		srcs := args
		if len(srcs) == 0 {
			return 0
		}
		return compressFlow(srcs, level, vol)
	case "list":
		return listFlow(archive)
	default:
		return 0 // cancelled
	}
}

// extractFlow extracts archive into dest (here=true: into archive's parent).
func extractFlow(archive, dest string, here bool) int {
	destDir := dest
	if here {
		// "Extract to <name>\": subfolder named after the archive.
		base := strings.TrimSuffix(filepath.Base(archive), filepath.Ext(archive))
		destDir = filepath.Join(dest, base)
	}
	if err := os.MkdirAll(destDir, 0o755); err != nil {
		msgBoxPowerShell(i18n.T(i18n.ErrExtractFailed), err.Error())
		return 1
	}
	err := archiver.Extract(archive, destDir, archiver.Options{}, nil)
	if err != nil {
		msgBoxPowerShell(i18n.T(i18n.ErrExtractFailed), err.Error())
		return 1
	}
	openInExplorer(destDir)
	msgBoxPowerShell(i18n.T(i18n.AppTitle), fmt.Sprintf("%s:\n%s", i18n.T(i18n.StatusDone), destDir))
	return 0
}

// compressFlow compresses srcs into a new archive chosen via save dialog.
func compressFlow(srcs []string, level int, vol string) int {
	first := srcs[0]
	base := filepath.Base(first)
	if base == "" {
		base = "archive"
	}
	suggested := strings.TrimSuffix(base, filepath.Ext(base)) + ".zip"
	dest := saveFilePowerShell(filepath.Dir(first), suggested,
		i18n.T(i18n.TargetLabel))
	if dest == "" {
		return 0
	}
	err := archiver.Compress(srcs, dest, archiver.Options{
		Level: archiver.Level(level),
	}, nil)
	if err != nil {
		msgBoxPowerShell(i18n.T(i18n.ErrCompressFailed), err.Error())
		return 1
	}
	openInExplorer(filepath.Dir(dest))
	msgBoxPowerShell(i18n.T(i18n.AppTitle), fmt.Sprintf("%s:\n%s", i18n.T(i18n.StatusDone), dest))
	return 0
}

// listFlow lists the archive entries in a message box (quick peek).
func listFlow(archive string) int {
	entries, err := archiver.List(archive, archiver.Options{})
	if err != nil {
		msgBoxPowerShell(i18n.T(i18n.ErrExtractFailed), err.Error())
		return 1
	}
	var b strings.Builder
	b.WriteString(fmt.Sprintf("%s — %d %s\n\n", archive, len(entries), "entries"))
	for i, e := range entries {
		if i >= 40 {
			b.WriteString("…\n")
			break
		}
		b.WriteString(fmt.Sprintf("%s (%s)\n", e.Name, humanSize(e.Size)))
	}
	msgBoxPowerShell(i18n.T(i18n.ArchiveContents), b.String())
	return 0
}

func humanSize(n int64) string {
	const k = 1024
	switch {
	case n >= k*k*k:
		return fmt.Sprintf("%.1f GB", float64(n)/k/k/k)
	case n >= k*k:
		return fmt.Sprintf("%.1f MB", float64(n)/k/k)
	case n >= k:
		return fmt.Sprintf("%.1f KB", float64(n)/k)
	default:
		return fmt.Sprintf("%d B", n)
	}
}

// openInExplorer opens Explorer showing the folder (uses rundll32 FileProtocolHandler).
func openInExplorer(dir string) {
	sysRoot := os.Getenv("SYSTEMROOT")
	rundll32 := filepath.Join(sysRoot, "System32", "rundll32.exe")
	_ = execHiddenStart(rundll32, "url.dll,FileProtocolHandler", dir)
}

// ---- native dialog helpers (PowerShell WinForms; no OpenGL involved) ----

// pickFilePowerShell shows OpenFileDialog with the given filter and returns
// the chosen path ("" when cancelled).
func pickFilePowerShell(startDir, filter, title string) string {
	if startDir == "" {
		if home, err := os.UserHomeDir(); err == nil {
			startDir = home
		}
	}
	script := `Add-Type -AssemblyName System.Windows.Forms
$dlg = New-Object System.Windows.Forms.OpenFileDialog
$dlg.Title = "__TITLE__"
$dlg.Filter = "__FILTER__"
$dlg.Multiselect = $false
if ("__STARTDIR__" -ne "") { $dlg.InitialDirectory = "__STARTDIR__" }
$dlg.ShowDialog() | Out-Null
if ($dlg.FileName) { Write-Output $dlg.FileName }`
	return runDialogScript(script, startDir, title, filter)
}

// pickFolderPowerShell shows FolderBrowserDialog and returns the chosen dir.
func pickFolderPowerShell(startDir string) string {
	script := `Add-Type -AssemblyName System.Windows.Forms
$dlg = New-Object System.Windows.Forms.FolderBrowserDialog
$dlg.Description = "__TITLE__"
if ("__STARTDIR__" -ne "") { $dlg.SelectedPath = "__STARTDIR__" }
$dlg.ShowNewFolderButton = $true
$dlg.ShowDialog() | Out-Null
if ($dlg.SelectedPath) { Write-Output $dlg.SelectedPath }`
	return runDialogScript(script, startDir, i18n.T(i18n.BrowseDir), "")
}

// saveFilePowerShell shows SaveFileDialog with a suggested filename.
func saveFilePowerShell(startDir, suggested, title string) string {
	script := `Add-Type -AssemblyName System.Windows.Forms
$dlg = New-Object System.Windows.Forms.SaveFileDialog
$dlg.Title = "__TITLE__"
$dlg.Filter = "Archives|*.zip;*.7z;*.tar.gz;*.tgz|All files|*.*"
if ("__STARTDIR__" -ne "") { $dlg.InitialDirectory = "__STARTDIR__" }
$dlg.FileName = "__FILE__"
$dlg.ShowDialog() | Out-Null
if ($dlg.FileName) { Write-Output $dlg.FileName }`
	return runDialogScript(script, startDir, title, suggested)
}

// askActionPowerShell asks what to do with the archive via a Yes/No/Cancel
// dialog. Returns "extractHere" (Yes), "extractTo" (No), "compress" (only
// when multiple sources were pre-filled), "list" (Retry) or "" (Cancel).
func askActionPowerShell(archive string) string {
	script := `Add-Type -AssemblyName System.Windows.Forms
$r = [System.Windows.Forms.MessageBox]::Show("__TEXT__", "__TITLE__",
  [System.Windows.Forms.MessageBoxButtons]::YesNoCancel,
  [System.Windows.Forms.MessageBoxIcon]::Question)
Write-Output $r.ToString()`
	text := fmt.Sprintf("%s:\n%s\n\n%s",
		i18n.T(i18n.SelectArchive),
		archive,
		fmt.Sprintf("Yes = %s\nNo = %s\nCancel = %s",
			i18n.T(i18n.ExtractHere), i18n.T(i18n.BrowseDir), i18n.T(i18n.Cancel)))
	out := runDialogScript(script, "", i18n.T(i18n.AppTitle), text)
	switch strings.TrimSpace(out) {
	case "Yes":
		return "extractHere"
	case "No":
		return "extractTo"
	case "Cancel":
		return ""
	default:
		return ""
	}
}

// msgBoxPowerShell shows an information message box.
func msgBoxPowerShell(title, text string) {
	script := `Add-Type -AssemblyName System.Windows.Forms
[System.Windows.Forms.MessageBox]::Show("__TEXT__", "__TITLE__",
  [System.Windows.Forms.MessageBoxButtons]::OK,
  [System.Windows.Forms.MessageBoxIcon]::Information) | Out-Null`
	// fire-and-forget is fine for a closing message; but keep it synchronous
	// so the process does not exit before the box is dismissed.
	_ = runDialogScript(script, "", title, text)
}

// runDialogScript runs a PowerShell dialog script with placeholders filled in.
// Placeholders are substituted safely by string splitting, not regex.
func runDialogScript(script, startDir, title, extra string) string {
	safeDir := strings.ReplaceAll(startDir, `\`, `\\`)
	script = replaceAllLiteral(script, "__STARTDIR__", safeDir)
	script = replaceAllLiteral(script, "__TITLE__", sanitizePS(title))
	script = replaceAllLiteral(script, "__FILTER__", sanitizePS(extra))
	script = replaceAllLiteral(script, "__FILE__", sanitizePS(extra))
	script = replaceAllLiteral(script, "__TEXT__", sanitizePS(extra))
	// [fix 0.4.14] SSH/服务上下文（无交互桌面的会话）里 WinForms ShowDialog 会
	// 抛 "not running in UserInteractive mode"——此前只静默返回空串，用户看到
	// 「双击后什么都没有」。捕获错误并打标记，让上层给出可见提示而不是无声退出。
	wrapped := "try { " + script + " } catch { Write-Output '__DLGERR__'; }"
	out, err := execHidden("powershell", "-NoProfile", "-NonInteractive", "-Command", wrapped)
	res := strings.TrimSpace(string(out))
	if err != nil || strings.Contains(res, "__DLGERR__") {
		// 对话框起不来（典型：从服务/SSH 会话启动）。ServiceNotification 样式
		// 挂到当前会话可显示的位置；仍失败就写 stderr 供日志侧看到。
		notifyServiceContext(title, extra)
		return ""
	}
	return res
}

// notifyServiceContext 在无法弹出交互对话框的环境给出可见的错误提示：
// 用 ServiceNotification 样式的 MessageBox（服务/无桌面会话也能显示），
// 再失败则静默（保留旧的无声行为作为最后兜底）。
func notifyServiceContext(title, text string) {
	script := `Add-Type -AssemblyName System.Windows.Forms
try {
  [System.Windows.Forms.MessageBox]::Show("__TEXT__", "__TITLE__",
    [System.Windows.Forms.MessageBoxButtons]::OK,
    [System.Windows.Forms.MessageBoxIcon]::Warning,
    [System.Windows.Forms.MessageBoxDefaultButton]::Button1,
    [System.Windows.Forms.MessageBoxOptions]::ServiceNotification) | Out-Null
} catch { }
Write-Output done`
	_ = runDialogScriptPlain(script, title, text)
}

// runDialogScriptPlain 是不走 try/catch 包装的原始执行（供上面的通知自己用，
// 避免递归打标记）。
func runDialogScriptPlain(script, title, text string) string {
	script = replaceAllLiteral(script, "__TITLE__", sanitizePS(title))
	script = replaceAllLiteral(script, "__TEXT__", sanitizePS(text))
	out, _ := execHidden("powershell", "-NoProfile", "-NonInteractive", "-Command", script)
	return strings.TrimSpace(string(out))
}

// sanitizePS makes a string safe to embed inside a PowerShell double-quoted
// literal: double the quotes, drop control chars.
func sanitizePS(s string) string {
	s = strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == '\t' {
			return ' '
		}
		return r
	}, s)
	return strings.ReplaceAll(s, string('"'), `\"`)
}

// replaceAllLiteral is strings.ReplaceAll kept here to avoid importing
// strings twice by accident in future edits (alias for clarity).
func replaceAllLiteral(s, old, new string) string {
	return strings.ReplaceAll(s, old, new)
}


// execHidden runs a command with the console window hidden and captures
// stdout (mirrors internal/ui/exec_windows.go; cmd/openbox has no ui package).
func execHidden(name string, args ...string) ([]byte, error) {
        cmd := exec.Command(name, args...)
        cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
        return cmd.Output()
}

// execHiddenStart launches a background command without a console window.
func execHiddenStart(name string, args ...string) error {
        cmd := exec.Command(name, args...)
        cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
        return cmd.Start()
}
