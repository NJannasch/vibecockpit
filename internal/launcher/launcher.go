package launcher

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"vibecockpit/internal/config"
	"vibecockpit/internal/inventory"
	"vibecockpit/internal/provider"
)

func Launch(cfg *config.Config, prov provider.Provider, sess provider.Session) error {
	bin, args := prov.ResumeCommand(sess)
	return launch(cfg, prov.Name(), bin, args, sess.ProjectPath)
}

func LaunchNew(cfg *config.Config, prov provider.Provider, dir string) error {
	bin, args := prov.NewCommand(dir)
	return launch(cfg, prov.Name(), bin, args, dir)
}

func launch(cfg *config.Config, provName, bin string, args []string, dir string) error {
	binPath := resolveBinary(cfg, provName, bin)
	if binPath == "" {
		hint := inventory.InstallHint(bin)
		if hint != "" {
			return fmt.Errorf(
				"could not find %q in PATH.\n\n"+
					"Install it with:\n\n  %s\n\n"+
					"Or set a custom path in Settings → Provider binary paths.", bin, hint)
		}
		configPath := config.Path()
		return fmt.Errorf(
			"could not find %q in PATH. Configure its location in settings:\n\n"+
				"  provider_paths:\n"+
				"    %s: /path/to/%s\n\n"+
				"Config file: %s", bin, provName, bin, configPath)
	}

	switch cfg.Terminal {
	case "", "default":
		return execReplace(cfg, binPath, bin, args, dir)
	case "custom":
		return launchCustom(cfg, cfg.CustomTermCmd, binPath, args, dir)
	default:
		return launchTerminal(cfg, cfg.Terminal, binPath, args, dir)
	}
}

func resolveBinary(cfg *config.Config, provName, bin string) string {
	if p, ok := cfg.ProviderPaths[provName]; ok {
		p = expandHome(p)
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}

	if p, err := exec.LookPath(bin); err == nil {
		return p
	}

	return ""
}

func expandHome(path string) string {
	if strings.HasPrefix(path, "~/") {
		home, _ := os.UserHomeDir()
		return home + path[1:]
	}
	return path
}

func execReplace(cfg *config.Config, binPath, bin string, args []string, dir string) error {
	if dir != "" {
		if err := os.Chdir(dir); err != nil {
			return err
		}
	}
	argv := append([]string{bin}, args...)
	return syscall.Exec(binPath, argv, envForLaunch(cfg, binPath))
}

// envForLaunch prepends extra_path directories and the binary's parent dir to PATH.
func envForLaunch(cfg *config.Config, binPath string) []string {
	env := os.Environ()

	var prepend []string
	for _, p := range cfg.ExtraPath {
		prepend = append(prepend, expandHome(p))
	}
	// Also add the binary's own directory so #!/usr/bin/env node finds the right node
	binDir := filepath.Dir(binPath)
	if binDir != "." && binDir != "" {
		prepend = append(prepend, binDir)
	}

	if len(prepend) == 0 {
		return env
	}

	extra := strings.Join(prepend, string(os.PathListSeparator))
	for i, e := range env {
		if strings.HasPrefix(e, "PATH=") {
			env[i] = "PATH=" + extra + string(os.PathListSeparator) + e[5:]
			break
		}
	}
	return env
}

func shellQuote(s string) string {
	if s == "" {
		return "''"
	}
	if !strings.ContainsAny(s, " \t\n\"'\\$`!#&|;(){}[]<>?*~") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'"
}

func launchTerminal(cfg *config.Config, terminal, binPath string, args []string, dir string) error {
	fullCmd := shellQuote(binPath)
	for _, a := range args {
		fullCmd += " " + shellQuote(a)
	}

	var cmd *exec.Cmd
	switch terminal {
	case "kitty":
		cmd = exec.Command("kitty", append([]string{"--directory", dir}, append([]string{binPath}, args...)...)...)
	case "alacritty":
		cmd = exec.Command("alacritty", append([]string{"--working-directory", dir, "-e"}, append([]string{binPath}, args...)...)...)
	case "wezterm":
		cmd = exec.Command("wezterm", append([]string{"start", "--cwd", dir, "--"}, append([]string{binPath}, args...)...)...)
	case "ghostty":
		cmd = exec.Command("ghostty", append([]string{"--working-directory=" + dir, "-e"}, append([]string{binPath}, args...)...)...)
	case "hyper":
		cmd = exec.Command("hyper", append([]string{binPath}, args...)...)
		cmd.Dir = dir
	case "gnome-terminal":
		cmd = exec.Command("gnome-terminal", append([]string{"--working-directory=" + dir, "--"}, append([]string{binPath}, args...)...)...)
	case "konsole":
		cmd = exec.Command("konsole", append([]string{"--workdir", dir, "-e"}, append([]string{binPath}, args...)...)...)
	case "xterm":
		cmd = exec.Command("xterm", "-e", "cd "+shellQuote(dir)+" && "+fullCmd)
	case "iterm2":
		script := fmt.Sprintf(`tell application "iTerm2"
			create window with default profile command "cd %s && %s"
		end tell`, shellQuote(dir), fullCmd)
		cmd = exec.Command("osascript", "-e", script)
	case "terminal.app":
		script := fmt.Sprintf(`tell application "Terminal"
			do script "cd %s && %s"
			activate
		end tell`, shellQuote(dir), fullCmd)
		cmd = exec.Command("osascript", "-e", script)
	default:
		return fmt.Errorf("unsupported terminal: %s", terminal)
	}

	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Env = envForLaunch(cfg, binPath)
	return cmd.Start()
}

func launchCustom(_ *config.Config, tmpl, binPath string, args []string, dir string) error {
	fullCmd := shellQuote(binPath)
	for _, a := range args {
		fullCmd += " " + shellQuote(a)
	}

	expanded := strings.ReplaceAll(tmpl, "{dir}", shellQuote(dir))
	expanded = strings.ReplaceAll(expanded, "{cmd}", fullCmd)
	expanded = strings.ReplaceAll(expanded, "{bin}", shellQuote(binPath))

	cmd := exec.Command("sh", "-c", expanded)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd.Start()
}
