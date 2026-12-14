package main

import (
	"flag"
	"fmt"
	"os"
)

var appVersion = "1.0.0"

func main() {
	headless := flag.Bool("headless", false, "run without a tray icon (logs to the console)")
	minimized := flag.Bool("minimized", false, "do not open the settings page on start")
	flag.Parse()

	store, err := LoadConfig()
	if err != nil {
		fatal("Could not read the settings file: " + err.Error())
	}
	logger := NewLogger(*headless)
	logger.Printf("Lumia 2-PC Bridge %s starting.", appVersion)

	bridge := NewBridge(store, logger)
	monitor := NewMonitor(bridge)
	ui := NewUI(store, bridge, monitor, logger)
	ln, err := ui.Listen()
	if err != nil {
		fatal("Could not start the settings page: " + err.Error())
	}
	go func() {
		if err := ui.Serve(ln); err != nil {
			logger.Printf("ERROR settings page stopped: %v", err)
		}
	}()
	logger.Printf("Settings page: %s", ui.URL())

	bridge.Start()
	go monitor.Run()

	if !store.Get().Ready() || !*minimized {
		if !*headless || !store.Get().Ready() {
			_ = openBrowser(ui.URL())
		}
	}

	if *headless {
		select {}
	}
	runTray(ui, monitor, logger)
}

func fatal(msg string) {
	showError("Lumia 2-PC Bridge", msg)
	fmt.Fprintln(os.Stderr, msg)
	os.Exit(1)
}
