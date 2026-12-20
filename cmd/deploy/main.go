package main

import (
	"flag"
	"fmt"
	"os"
	"strings"

	"github.com/viruslox/vlx_frameflow/internal/deploy"
)

func main() {
	opts := deploy.DefaultOptions()

	roleFlag := flag.String("role", "", "Explicit host role: server or client (auto-detected if already installed)")
	checkFlag := flag.Bool("check", false, "Run read-only environment and inconsistency doctor without modifying anything")
	doctorFlag := flag.Bool("doctor", false, "Alias for --check")
	yesFlag := flag.Bool("yes", false, "Auto-confirm install/update prompts")
	yFlag := flag.Bool("y", false, "Alias for --yes")
	noStartFlag := flag.Bool("no-start", false, "Do not start services after install/update")
	baseDirFlag := flag.String("base-dir", opts.BaseDir, "Target installation directory")

	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage (as root): /home/<user>/Projects/VLX_FrameFlow/deploy [options]\n\n")
		fmt.Fprintf(os.Stderr, "Unified installer, updater, and environment doctor for VLX_FrameFlow (Server VPS & Client SBC).\n\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	switch strings.ToLower(strings.TrimSpace(*roleFlag)) {
	case "":
		opts.Role = deploy.RoleUnknown
	case "server", "srv":
		opts.Role = deploy.RoleServer
	case "client", "sbc":
		opts.Role = deploy.RoleClient
	default:
		fmt.Fprintf(os.Stderr, "Error: invalid --role %q (expected 'server' or 'client')\n", *roleFlag)
		os.Exit(2)
	}

	opts.CheckOnly = *checkFlag || *doctorFlag
	opts.AutoYes = *yesFlag || *yFlag
	opts.NoStart = *noStartFlag
	opts.BaseDir = *baseDirFlag

	if err := deploy.Run(opts); err != nil {
		fmt.Fprintf(os.Stderr, "\nDeploy failed: %v\n", err)
		os.Exit(1)
	}
}
