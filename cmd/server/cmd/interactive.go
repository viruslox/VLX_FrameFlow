package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/viruslox/vlx_frameflow/internal/sysutils"
)

func runInteractiveMenu() {
	for {
		fmt.Println("        VLX FrameFlow Setup (SERVER)    ")
		fmt.Println("========================================")
		fmt.Println("1) Install and configure Server components (Shadowsocks, MLVPN)")
		fmt.Println("2) Complete Clean Up / Roll back")
		fmt.Println("3) Exit")
		fmt.Print("Select: ")

		var opt string
		if _, err := fmt.Scanln(&opt); err != nil {
			if errors.Is(err, io.EOF) {
				return
			}
		}

		os.Setenv("FRAMEFLOW_ROLE", "SERVER")

		switch opt {
		case "1":
			if err := setupServerComponents(); err != nil {
				sysutils.Error("Server setup did not complete: %v", err)
			}
		case "2":
			sysutils.RunRollback()
		case "3":
			os.Exit(0)
		default:
			fmt.Println("Invalid")
		}
	}
}
