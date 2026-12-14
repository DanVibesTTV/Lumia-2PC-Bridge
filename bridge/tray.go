package main

import (
	_ "embed"
	"os"

	"fyne.io/systray"
)

var (
	//go:embed assets/tray_ok.ico
	iconOK []byte
	//go:embed assets/tray_warn.ico
	iconWarn []byte
	//go:embed assets/tray_off.ico
	iconOff []byte
)

func runTray(ui *UI, monitor *Monitor, logger *Logger) {
	systray.Run(func() {
		systray.SetIcon(iconOff)
		systray.SetTitle("Lumia 2-PC Bridge")
		systray.SetTooltip("Lumia 2-PC Bridge")

		mStatus := systray.AddMenuItem("Starting…", "")
		mStatus.Disable()
		systray.AddSeparator()
		mOpen := systray.AddMenuItem("Open settings", "Pairing, status and activity log")
		mLogs := systray.AddMenuItem("Open log folder", "")
		var mAuto *systray.MenuItem
		if autostartSupported {
			mAuto = systray.AddMenuItemCheckbox("Start with Windows", "", autostartEnabled())
		}
		systray.AddSeparator()
		mQuit := systray.AddMenuItem("Quit", "Stop forwarding game alerts")

		var lastIcon string
		monitor.notify = func(st Status) {
			icon, name := iconOff, "off"
			switch st.State {
			case "ok":
				icon, name = iconOK, "ok"
			case "warn", "error":
				icon, name = iconWarn, "warn"
			}
			if name != lastIcon {
				systray.SetIcon(icon)
				lastIcon = name
			}
			text := st.Message
			if len(text) > 120 {
				text = text[:117] + "…"
			}
			mStatus.SetTitle(text)
			tip := "Lumia 2-PC Bridge — " + text
			if len(tip) > 127 {
				tip = tip[:124] + "…"
			}
			systray.SetTooltip(tip)
		}
		monitor.refreshLocal()

		go func() {
			for {
				select {
				case <-mOpen.ClickedCh:
					_ = openBrowser(ui.URL())
				case <-mLogs.ClickedCh:
					_ = openFolder(appDir())
				case <-mQuit.ClickedCh:
					logger.Printf("Quitting.")
					systray.Quit()
				}
			}
		}()
		if mAuto != nil {
			go func() {
				for range mAuto.ClickedCh {
					want := !mAuto.Checked()
					if err := setAutostart(want); err != nil {
						logger.Printf("ERROR start with Windows: %v", err)
						continue
					}
					if want {
						mAuto.Check()
					} else {
						mAuto.Uncheck()
					}
				}
			}()
		}
	}, func() { os.Exit(0) })
}
