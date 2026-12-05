package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"
)

const version = "nodebox/2.5"

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func main() {
	log.SetFlags(0)
	cmd := ""
	if len(os.Args) > 1 {
		cmd = os.Args[1]
	}
	switch cmd {
	case "":
		runWelcome()
	case "serve":
		runServe()
	case "share":
		runShare()
	case "setup":
		runSetup(os.Args[2:])
	case "status":
		runStatus()
	case "uninstall":
		runUninstall(os.Args[2:])
	case "version", "-v", "--version":
		fmt.Println(version)
	case "help", "-h", "--help":
		usage()
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", cmd)
		fmt.Fprintf(os.Stderr, "this is %s - if you expected a command that is not listed\n", version)
		fmt.Fprintf(os.Stderr, "below, this build is older than the one that has it.\n")
		usage()
		os.Exit(2)
	}
}

func runWelcome() {
	port := env("NODEBOX_PORT", "8099")
	user := ""
	if a, err := loadAuth(env("NODEBOX_AUTH", defaultAuthPath())); err == nil {
		user = a.user
	}
	fmt.Println("nodebox — your private vault")
	fmt.Println()
	if user != "" {
		fmt.Println("  Open this in your browser (copy the whole line):")
		fmt.Println()
		fmt.Println("      http://127.0.0.1:" + port)
		fmt.Println()
		fmt.Printf("  Username:  %s  (your computer account name)\n", user)
		fmt.Println("  Password:  the one you chose when you set it up")
	} else {
		fmt.Println("  Not set up yet. Run:  nodebox setup")
	}
	fmt.Println()
	fmt.Println("  Already installed and just checking?  nodebox status")
	fmt.Println("  Starting it by hand?                  nodebox serve")
	fmt.Println("  Taking it all out again?              nodebox uninstall")
	fmt.Println("  Want the full list?                   nodebox help")
	fmt.Println()
	fmt.Printf("  (%s)\n", version)
}

func usage() {
	fmt.Print(`nodebox — a private file vault with expiring share links

  nodebox serve          run the vault UI     (NODEBOX_ROOT, NODEBOX_BIND,
                                              NODEBOX_PORT, NODEBOX_AUTH,
                                              NODEBOX_SHARE_BASE)
  nodebox share          run share links      (NODEBOX_SHARE_ROOT,
                                              NODEBOX_SHARE_BIND, NODEBOX_SHARE_PORT)
  nodebox setup [flags]  create the vault folder and the login
  nodebox status         print what this install is configured to do
  nodebox uninstall      remove nodebox (asks first; --yes to act)
  nodebox version        print the version

setup flags:
  -root DIR        where files live        (default ~/nodebox)
  -user NAME       the login name          (default $USER)
  -auth FILE       auth file               (default ~/.config/nodebox/auth)
  -share-base URL  public base for links   (default https://<host>.<tailnet>.ts.net:8443)
`)
}

func runServe() {
	root := env("NODEBOX_ROOT", "")
	if root == "" {
		fmt.Fprintln(os.Stderr, "FATAL: NODEBOX_ROOT is not set (run: nodebox setup)")
		os.Exit(1)
	}
	authPath := env("NODEBOX_AUTH", defaultAuthPath())
	auth, err := loadAuth(authPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: cannot read auth file %s: %v\n", authPath, err)
		os.Exit(1)
	}
	st, err := os.Stat(root)
	if err != nil || !st.IsDir() {
		fmt.Fprintf(os.Stderr, "FATAL: %s is not a directory (is the vault open?)\n", root)
		os.Exit(1)
	}
	app := &arkApp{
		root:      root,
		shares:    filepath.Join(root, ".shares"),
		shareBase: strings.TrimRight(env("NODEBOX_SHARE_BASE", ""), "/"),
		auth:      auth,
		th:        newThrottle(),
		version:   version,
	}
	bind := env("NODEBOX_BIND", "127.0.0.1")
	port := env("NODEBOX_PORT", "8099")
	addr := fmt.Sprintf("%s:%s", bind, port)
	log.Printf("nodebox is running")
	log.Printf("  open this in your browser:  http://127.0.0.1:%s", port)
	log.Printf("  username: %s", auth.user)
	log.Printf("  password: the one you chose when you set it up")
	log.Printf("  files: %s", root)
	srv := &http.Server{Addr: addr, Handler: app, ReadHeaderTimeout: 15 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func runShare() {
	root := env("NODEBOX_SHARE_ROOT", "")
	if root == "" {
		fmt.Fprintln(os.Stderr, "FATAL: NODEBOX_SHARE_ROOT is not set")
		os.Exit(1)
	}
	if err := os.MkdirAll(root, 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: share root %s unusable: %v\n", root, err)
		os.Exit(1)
	}
	s := &shareServer{root: root, th: newThrottle()}
	go s.sweep()
	addr := fmt.Sprintf("%s:%s", env("NODEBOX_SHARE_BIND", "127.0.0.1"), env("NODEBOX_SHARE_PORT", "8443"))
	log.Printf("%s share service listening on %s serving %s", version, addr, root)
	srv := &http.Server{Addr: addr, Handler: s, ReadHeaderTimeout: 15 * time.Second}
	log.Fatal(srv.ListenAndServe())
}

func defaultAuthPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "nodebox", "auth")
}

func defaultRoot() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "nodebox")
}

func runSetup(args []string) {
	fs := flag.NewFlagSet("setup", flag.ExitOnError)
	root := fs.String("root", defaultRoot(), "where the files live")
	user := fs.String("user", env("USER", "nodebox"), "login name")
	authPath := fs.String("auth", defaultAuthPath(), "auth file")
	base := fs.String("share-base", "", "public base URL for share links")
	fs.Parse(args)

	if err := os.MkdirAll(*root, 0o700); err != nil {
		fatal("cannot create %s: %v", *root, err)
	}
	if err := os.MkdirAll(filepath.Dir(*authPath), 0o700); err != nil {
		fatal("cannot create %s: %v", filepath.Dir(*authPath), err)
	}
	if _, err := os.Stat(*authPath); err == nil {
		fmt.Printf("an account already exists at %s\n", *authPath)
		fmt.Print("replace it? [y/N] ")
		if !strings.HasPrefix(strings.ToLower(readLine()), "y") {
			fmt.Println("left alone")
			return
		}
	}
	fmt.Printf("choose a password for %q (nothing is echoed)\n", *user)
	first := readPassword("password: ")
	if len(first) < 8 {
		fatal("password must be at least 8 characters")
	}
	second := readPassword("again: ")
	if first != second {
		fatal("the two passwords do not match")
	}
	salt := randomBytes(16)
	hash := pbkdf2SHA256([]byte(first), salt, 260000, 32)
	line := fmt.Sprintf("%s$pbkdf2-sha256$%d$%s$%s\n", *user, 260000, hexOf(salt), hexOf(hash))
	tmp := *authPath + ".tmp"
	if err := os.WriteFile(tmp, []byte(line), 0o600); err != nil {
		fatal("cannot write auth file: %v", err)
	}
	if err := os.Rename(tmp, *authPath); err != nil {
		fatal("cannot write auth file: %v", err)
	}
	if _, err := os.Stat(filepath.Join(*root, ".shares")); os.IsNotExist(err) {
		os.MkdirAll(filepath.Join(*root, ".shares"), 0o700)
	}
	fmt.Println()
	fmt.Println("  ------------------------------------------------------------")
	fmt.Println("  Open this in your browser (copy the whole line):")
	fmt.Println()
	fmt.Println("      http://127.0.0.1:8099")
	fmt.Println()
	fmt.Printf("  Username:  %s\n", *user)
	fmt.Println("             <- that's you; it is just your computer account name")
	fmt.Printf("  Password:  the one you just typed\n")
	fmt.Println("  ------------------------------------------------------------")
	fmt.Println()
	fmt.Printf("  Your files live in:  %s\n", *root)
	if *base != "" {
		fmt.Printf("  Share links look like:  %s/s/<token>\n", strings.TrimRight(*base, "/"))
	} else {
		fmt.Println("  Share links: not set up yet (needs NODEBOX_SHARE_BASE)")
	}
}

func runStatus() {
	root := env("NODEBOX_ROOT", "")
	port := env("NODEBOX_PORT", "8099")
	user := ""
	if a, err := loadAuth(env("NODEBOX_AUTH", defaultAuthPath())); err == nil {
		user = a.user
	}
	fmt.Println("Open this in your browser:  http://127.0.0.1:" + port)
	if user != "" {
		fmt.Printf("Username:                   %s  (your computer account name)\n", user)
	}
	fmt.Println("Password:                   the one you chose when you set it up")
	fmt.Println()
	fmt.Printf("version     %s\n", version)
	fmt.Printf("root        %s\n", root)
	fmt.Printf("auth        %s\n", env("NODEBOX_AUTH", defaultAuthPath()))
	fmt.Printf("ui bind     %s:%s\n", env("NODEBOX_BIND", "127.0.0.1"), env("NODEBOX_PORT", "8099"))
	fmt.Printf("share bind  %s:%s\n", env("NODEBOX_SHARE_BIND", "127.0.0.1"), env("NODEBOX_SHARE_PORT", "8443"))
	fmt.Printf("share base  %s\n", env("NODEBOX_SHARE_BASE", "(unset)"))
	if root != "" {
		if st, err := os.Stat(root); err == nil && st.IsDir() {
			items, _ := os.ReadDir(root)
			fmt.Printf("contents    %d entries\n", len(items))
		} else {
			fmt.Println("contents    unavailable (vault closed?)")
		}
	}
	out, err := json.MarshalIndent(map[string]any{"ok": true}, "", "  ")
	if err == nil {
		_ = out
	}
}

// One scanner for the whole process. A fresh bufio.Scanner per call swallows
// every line already buffered, so two prompts reading from a pipe would see the
// first line twice and run out of input.
var (
	stdinOnce sync.Once
	stdinScan *bufio.Scanner
)

func readLine() string {
	stdinOnce.Do(func() { stdinScan = bufio.NewScanner(os.Stdin) })
	if stdinScan.Scan() {
		return strings.TrimSpace(stdinScan.Text())
	}
	return ""
}

// readPassword turns echo off with stty, which exists on both macOS and Linux
// and avoids pulling in a terminal package for one prompt.
func readPassword(prompt string) string {
	fmt.Print(prompt)
	cmd := exec.Command("stty", "-echo")
	cmd.Stdin = os.Stdin
	restore := func() {
		c := exec.Command("stty", "echo")
		c.Stdin = os.Stdin
		c.Run()
	}
	if err := cmd.Run(); err != nil {
		// no tty: read a plain line
		return readLine()
	}
	defer restore()
	line := readLine()
	fmt.Println()
	return line
}

func fatal(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "FATAL: "+format+"\n", a...)
	os.Exit(1)
}

var _ = syscall.Getpid
