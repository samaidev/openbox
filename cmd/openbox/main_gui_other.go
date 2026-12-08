//go:build !windows
// +build !windows

// main_gui_other.go — macOS/Linux GUI: the Fyne window (unchanged from the
// classic OpenBox UI). Windows uses win_gui_windows.go instead (no OpenGL).
package main

import (
        "fyne.io/fyne/v2/app"

        "github.com/samaidev/openbox/internal/assets"
        "github.com/samaidev/openbox/internal/ui"
)

func runGUI(initial *ui.InitialState, args []string, level int, vol string) {
        _ = args
        _ = level
        _ = vol
        a := app.NewWithID("io.github.samaidev.openbox")
        a.SetIcon(assets.AppIcon())
        w := ui.NewWithState(a, initial)
        w.ShowAndRun()
}
