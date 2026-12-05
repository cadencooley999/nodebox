package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

// uninstall removes nodebox and, unless told otherwise, the vault with it.
//
// It is deliberately paranoid: it prints the whole plan first, refuses to run
// without --yes, and refuses to delete anything that does not look like one of
// our own paths.

type uninstallTarget struct {
	label string
	path  string
	desc  string
	count int
	bytes int64
	gone  bool
}

func runUninstall(args []string) {
	yes, keepVault, force := false, false, false
	for _, a := range args {
		switch a {
		case "--yes", "-y":
			yes = true
		case "--keep-vault", "--keep-files":
			keepVault = true
		case "--force":
			force = true
		case "-h", "--help":
			fmt.Print(`nodebox uninstall — remove nodebox from this machine

  nodebox uninstall                 show what would be removed, change nothing
  nodebox uninstall --yes           remove the program, the settings and the vault
  nodebox uninstall --yes --keep-vault
                                    remove the program and settings, keep the files

The vault is an encrypted disk image. Deleting it deletes what is inside it, and
there is no way back: the passphrase cannot recover a deleted image.
`)
			return
		default:
			fatal("unknown option %q (try: nodebox uninstall --help)", a)
		}
	}

	home, err := os.UserHomeDir()
	if err != nil || home == "/" || home == "" {
		fatal("cannot work out your home directory")
	}

	exe, _ := os.Executable()
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		exe = resolved
	}
	appDir := filepath.Dir(exe)

	targets := []*uninstallTarget{
		{label: "program", path: appDir, desc: "the nodebox binary and its helper scripts"},
		{label: "command", path: filepath.Join(home, ".local/bin/nodebox"), desc: "the short name on your PATH"},
		{label: "settings", path: filepath.Join(home, ".config/nodebox"), desc: "web login, service settings"},
	}

	var launchAgents []string
	if runtime.GOOS == "darwin" {
		for _, l := range []string{"vault", "ui", "share"} {
			launchAgents = append(launchAgents,
				filepath.Join(home, "Library/LaunchAgents/net.nodebox."+l+".plist"))
		}
	}

	vaultDir, mountPoint := vaultLocations(home)
	if vaultDir != "" {
		if keepVault {
			targets = append(targets, &uninstallTarget{label: "vault", path: vaultDir,
				desc: "kept: --keep-vault"})
		} else {
			targets = append(targets, &uninstallTarget{label: "vault", path: vaultDir,
				desc: "the vault and everything in it"})
		}
	}

	// Sanity: never delete / , home, or something that is not ours.
	for _, t := range targets {
		if t.path == "" || t.path == "/" || t.path == home {
			fatal("refusing to touch %q", t.path)
		}
		base := strings.ToLower(filepath.Base(t.path))
		if base != "nodebox" && base != "nodebox.sparsebundle" && !strings.Contains(base, "nodebox") {
			if !force {
				fatal("refusing to delete %s: %q does not look like a nodebox path (use --force to override)",
					t.label, t.path)
			}
		}
		if !strings.HasPrefix(t.path, home) {
			// appDir can live outside home (e.g. /usr/local/bin); that is fine
			// only when it really is where this binary runs from.
			if t.path != appDir {
				fatal("refusing to delete %s outside your home directory: %s", t.label, t.path)
			}
		}
	}

	// Measure before promising anything.
	for _, t := range targets {
		t.count, t.bytes = measure(t.path)
	}

	vaultSize := ""
	for _, t := range targets {
		if t.label == "vault" {
			vaultSize = human(t.bytes)
		}
	}

	fmt.Println("nodebox uninstall")
	fmt.Println()
	if !yes {
		fmt.Println("  This is what would be removed:")
	} else {
		fmt.Println("  Removing:")
	}
	fmt.Println()
	for _, t := range targets {
		if t.count == 0 && t.bytes == 0 {
			if _, err := os.Lstat(t.path); err != nil {
				fmt.Printf("  %-9s %s\n", t.label, t.path+" (not installed)")
				t.gone = true
				continue
			}
		}
		size := ""
		if t.bytes > 0 {
			size = fmt.Sprintf("  %s", human(t.bytes))
		}
		items := ""
		if t.count > 1 && t.label != "vault" {
			items = fmt.Sprintf("  (%d entries)", t.count)
		}
		fmt.Printf("  %-9s %s%s%s\n", t.label, t.path, size, items)
		fmt.Printf("  %-9s %s\n", "", t.desc)
	}
	for _, p := range launchAgents {
		mark := ""
		if _, err := os.Lstat(p); err != nil {
			mark = " (not installed)"
		}
		fmt.Printf("  %-9s %s%s\n", "startup", p, mark)
	}
	if vaultSize != "" && !keepVault {
		fmt.Println()
		fmt.Printf("  The vault holds %s. Deleting it cannot be undone — the passphrase\n", vaultSize)
		fmt.Println("  is no help once the image is gone.")
	}

	if !yes {
		fmt.Println()
		fmt.Println("  Nothing has been touched.")
		fmt.Println()
		fmt.Println("  Do it:              nodebox uninstall --yes")
		fmt.Println("  Keep the files:     nodebox uninstall --yes --keep-vault")
		return
	}

	// --- act -------------------------------------------------------------
	fmt.Println()
	for _, l := range []string{"vault", "ui", "share"} {
		if runtime.GOOS != "darwin" {
			break
		}
		runQuiet("launchctl", "unload",
			filepath.Join(home, "Library/LaunchAgents/net.nodebox."+l+".plist"))
	}
	if runtime.GOOS == "darwin" && mountPoint != "" && !keepVault {
		runQuiet("hdiutil", "detach", mountPoint)
	}
	if runtime.GOOS == "darwin" {
		runQuiet("security", "delete-generic-password", "-s", "nodebox-vault")
	}

	var failed []string
	for _, t := range targets {
		if keepVault && t.label == "vault" {
			fmt.Printf("  kept     %s\n", t.path)
			continue
		}
		if _, err := os.Lstat(t.path); err != nil {
			continue
		}
		if err := os.RemoveAll(t.path); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", t.path, err))
			fmt.Printf("  FAILED   %s (%v)\n", t.path, err)
			continue
		}
		fmt.Printf("  removed  %s\n", t.path)
	}
	for _, p := range launchAgents {
		if _, err := os.Lstat(p); err != nil {
			continue
		}
		if err := os.Remove(p); err != nil {
			failed = append(failed, fmt.Sprintf("%s: %v", p, err))
			fmt.Printf("  FAILED   %s (%v)\n", p, err)
			continue
		}
		fmt.Printf("  removed  %s\n", p)
	}

	fmt.Println()
	if len(failed) > 0 {
		fmt.Println("  Some things could not be removed:")
		for _, f := range failed {
			fmt.Println("    " + f)
		}
		os.Exit(1)
	}
	fmt.Println("  nodebox is gone.")
	if keepVault {
		if runtime.GOOS == "darwin" {
			fmt.Printf("  The vault is still at\n    %s\n", vaultDir)
			fmt.Println("  Double-click it in Finder to mount it, or move it somewhere safe.")
		} else {
			fmt.Printf("  Your files are still at %s\n", vaultDir)
		}
	}
	fmt.Println()
	fmt.Println("  Still yours to undo by hand, if you set them up:")
	fmt.Println("    tailscale funnel reset      (turns off the share tunnel)")
	if runtime.GOOS == "darwin" {
		fmt.Println("    empty the Trash, if you moved the vault there earlier")
	}
}

// vaultLocations returns the vault directory and, on macOS, its mount point.
func vaultLocations(home string) (dir, mount string) {
	if runtime.GOOS == "darwin" {
		base := filepath.Join(home, "Library/Application Support/NodeBox")
		return base, filepath.Join(base, "mnt")
	}
	root := os.Getenv("NODEBOX_ROOT")
	if root == "" {
		root = filepath.Join(home, "nodebox")
	}
	return root, ""
}

func measure(path string) (count int, bytes int64) {
	info, err := os.Lstat(path)
	if err != nil {
		return 0, 0
	}
	if !info.IsDir() {
		return 1, info.Size()
	}
	filepath.Walk(path, func(_ string, fi os.FileInfo, err error) error {
		if err != nil || fi == nil {
			return nil
		}
		count++
		if !fi.IsDir() {
			bytes += fi.Size()
		}
		if count > 500000 {
			return filepath.SkipAll
		}
		return nil
	})
	return count, bytes
}

func runQuiet(name string, args ...string) {
	cmd := exec.Command(name, args...)
	cmd.Stdout, cmd.Stderr = nil, nil
	_ = cmd.Run()
}
