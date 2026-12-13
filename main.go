// gitsh — an interactive shell for git, in one file.
// Type git subcommands without the "git" prefix: `status`, `add .`, `commit -m "wip"`.

package main

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"

	"golang.org/x/term"
)

const banner = `gitsh — an interactive git shell. Type git commands without "git".

Features:
---
  status, add -p, commit -m "msg"   run git subcommands (a leading "git" is ok too)
  <Enter> on an empty line          run "git status"
  !cmd                              run cmd in your system shell, e.g. !ls -la
  cd <dir>                          change directory (no dir = repo root)
  a && b    a || b    a ; b         chain commands
  help                              show this message (sorry I hijacked this)
  git help                          required to show the actual git help messages

  exit, quit, :q, or Ctrl-D         leave gitsh
  Ctrl-C                            cancel the current line

  Tab completes commands, branches, tags, remotes, and files.
  Up/Down browse history (saved in ~/.gitsh_history).
---`

// ---------- colors ----------

const (
	reset  = "\x1b[0m"
	bold   = "\x1b[1m"
	red    = "\x1b[31m"
	green  = "\x1b[32m"
	yellow = "\x1b[33m"
	blue   = "\x1b[34m"
)

// ---------- main ----------

func main() {
	if _, err := exec.LookPath("git"); err != nil {
		fmt.Fprintln(os.Stderr, "gitsh: git not found in PATH")
		os.Exit(1)
	}

	// Let Ctrl-C reach child processes (git, pager, !cmd) without killing gitsh.
	// Notify (not Ignore) so children still get the default SIGINT behavior.
	signal.Notify(make(chan os.Signal, 1), os.Interrupt)

	// Not a terminal (e.g. `echo status | gitsh`): just run each line.
	if !term.IsTerminal(int(os.Stdin.Fd())) {
		sc := bufio.NewScanner(os.Stdin)
		status := 0
		for sc.Scan() {
			var quit bool
			if status, quit = runLine(sc.Text()); quit {
				break
			}
		}
		os.Exit(status)
	}

	fmt.Print(banner + "\n")

	hist := loadHistory()
	cancelled := false
	t := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{&ctrlCReader{r: os.Stdin}, os.Stdout}, "")
	t.History = hist
	t.AutoCompleteCallback = func(line string, pos int, key rune) (string, int, bool) {
		switch key {
		case '\t':
			return complete(t, line, pos)
		case ctrlCMarker: // see ctrlCReader
			cancelled = true
			return line + "^C", len(line) + 2, true
		}
		return "", 0, false
	}

	for {
		t.SetPrompt(prompt())
		if w, h, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
			t.SetSize(w, h)
		} else {
			t.SetSize(80, 24)
		}

		old, err := term.MakeRaw(int(os.Stdin.Fd()))
		if err != nil {
			fmt.Fprintln(os.Stderr, "gitsh:", err)
			os.Exit(1)
		}
		cancelled = false
		hist.skipNext = false
		line, err := t.ReadLine()
		term.Restore(int(os.Stdin.Fd()), old)

		if err == io.EOF { // Ctrl-D on an empty line
			fmt.Println()
			return
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "gitsh:", err)
			return
		}
		if cancelled {
			hist.dropLast() // don't keep "...^C" in history
			continue
		}
		if _, quit := runLine(line); quit {
			return
		}
	}
}

// ---------- running commands ----------

// runLine executes one line of input. Returns the last exit status and
// whether the user asked to quit.
func runLine(line string) (status int, quit bool) {
	if strings.TrimSpace(line) == "" {
		return runGit([]string{"status"}), false
	}
	for _, seg := range splitChain(line) {
		// Respect && / || based on the previous command's status.
		if (seg.op == "&&" && status != 0) || (seg.op == "||" && status == 0) {
			continue
		}
		cmd := strings.TrimSpace(seg.text)
		if cmd == "" {
			continue
		}
		if strings.HasPrefix(cmd, "!") {
			status = runShell(strings.TrimSpace(cmd[1:]))
			continue
		}
		args, err := splitWords(cmd)
		if err != nil {
			fmt.Fprintln(os.Stderr, "gitsh:", err)
			status = 1
			continue
		}
		switch args[0] {
		case "exit", "quit", ":q", ":exit":
			return status, true
		case "help", ":help", "?":
			fmt.Print(banner)
			status = 0
		case "cd", ":cd":
			status = changeDir(args[1:])
		case "git":
			if len(args) == 1 {
				args = []string{"git", "status"}
			}
			status = runGit(args[1:])
		default:
			status = runGit(args)
		}
	}
	return status, false
}

func runGit(args []string) int { return run(exec.Command("git", args...)) }

func runShell(cmdline string) int {
	if runtime.GOOS == "windows" {
		return run(exec.Command("cmd", "/C", cmdline))
	}
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	return run(exec.Command(sh, "-c", cmdline))
}

func run(c *exec.Cmd) int {
	c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
	err := c.Run()
	var exitErr *exec.ExitError
	switch {
	case err == nil:
		return 0
	case errors.As(err, &exitErr):
		return exitErr.ExitCode()
	default:
		fmt.Fprintln(os.Stderr, "gitsh:", err)
		return 127
	}
}

func changeDir(args []string) int {
	dir := gitOut("rev-parse", "--show-toplevel")
	if len(args) > 0 {
		dir = expandHome(args[0])
	}
	if dir == "" {
		dir, _ = os.UserHomeDir()
	}
	if err := os.Chdir(dir); err != nil {
		fmt.Fprintln(os.Stderr, "gitsh: cd:", err)
		return 1
	}
	return 0
}

// gitOut runs git quietly and returns trimmed stdout ("" on error).
func gitOut(args ...string) string {
	out, err := exec.Command("git", args...).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// ---------- prompt ----------

// prompt shows: dirname branch* ▸   (* = uncommitted changes, colored by state)
func prompt() string {
	cwd, _ := os.Getwd()
	dir := filepath.Base(cwd)

	out := gitOut("status", "--porcelain=v2", "--branch")
	if out == "" && gitOut("rev-parse", "--git-dir") == "" {
		return fmt.Sprintf("%s%s%s %s(not a repo)%s ▸ ", bold, dir, reset, red, reset)
	}

	branch, oid, dirty := "", "", false
	for _, l := range strings.Split(out, "\n") {
		switch {
		case strings.HasPrefix(l, "# branch.head "):
			branch = strings.TrimPrefix(l, "# branch.head ")
		case strings.HasPrefix(l, "# branch.oid "):
			oid = strings.TrimPrefix(l, "# branch.oid ")
		case l != "" && !strings.HasPrefix(l, "#"):
			dirty = true
		}
	}
	if branch == "(detached)" && len(oid) >= 7 {
		branch = oid[:7]
	}
	color, mark := green, ""
	if dirty {
		color, mark = yellow, "*"
	}
	return fmt.Sprintf("%s%s%s %s%s%s%s %s▸%s ", bold, dir, reset, color, branch, mark, reset, blue, reset)
}

// ---------- parsing ----------

type segment struct {
	op   string // operator BEFORE this segment: "", "&&", "||", ";"
	text string
}

// splitChain splits a line on &&, ||, and ; that are outside quotes.
func splitChain(line string) []segment {
	var segs []segment
	op, start := "", 0
	var quote byte
	for i := 0; i < len(line); i++ {
		c := line[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == ';':
			segs = append(segs, segment{op, line[start:i]})
			op, start = ";", i+1
		case (c == '&' || c == '|') && i+1 < len(line) && line[i+1] == c:
			segs = append(segs, segment{op, line[start:i]})
			op, start = string([]byte{c, c}), i+2
			i++
		}
	}
	return append(segs, segment{op, line[start:]})
}

// splitWords splits a command into arguments, honoring '...', "...", and \.
func splitWords(s string) ([]string, error) {
	var words []string
	var cur strings.Builder
	inWord := false
	var quote rune
	escaped := false
	for _, c := range s {
		switch {
		case escaped:
			cur.WriteRune(c)
			escaped = false
		case c == '\\' && quote != '\'':
			escaped, inWord = true, true
		case quote != 0:
			if c == quote {
				quote = 0
			} else {
				cur.WriteRune(c)
			}
		case c == '\'' || c == '"':
			quote, inWord = c, true
		case c == ' ' || c == '\t':
			if inWord {
				words = append(words, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(c)
			inWord = true
		}
	}
	if quote != 0 {
		return nil, fmt.Errorf("unterminated %c quote", quote)
	}
	if inWord {
		words = append(words, cur.String())
	}
	for i := range words {
		words[i] = expandHome(words[i])
	}
	return words, nil
}

func expandHome(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		if home, err := os.UserHomeDir(); err == nil {
			return home + p[1:]
		}
	}
	return p
}

// ---------- tab completion ----------

var builtins = []string{"exit", "quit", "help", "cd"}
var gitCommands []string // loaded lazily on first Tab

func complete(t *term.Terminal, line string, pos int) (string, int, bool) {
	before := line[:pos]
	wordStart := strings.LastIndexAny(before, " \t;&|") + 1
	word := before[wordStart:]

	// Is this the first word of a command (after start or an operator)?
	// "git <Tab>" counts too, so it completes subcommands.
	rest := strings.TrimSpace(before[:wordStart])
	if rest == "git" || strings.HasSuffix(rest, " git") {
		rest = strings.TrimSpace(strings.TrimSuffix(rest, "git"))
	}
	firstWord := rest == "" || strings.HasSuffix(rest, "&&") ||
		strings.HasSuffix(rest, "||") || strings.HasSuffix(rest, ";")

	var candidates []string
	if firstWord {
		if strings.HasPrefix(word, "!") {
			return "", 0, false
		}
		if gitCommands == nil {
			gitCommands = loadGitCommands()
		}
		candidates = append(append(candidates, builtins...), gitCommands...)
	} else {
		candidates = append(gitRefs(), filePaths(word)...)
	}

	matches := uniqueMatches(candidates, word)
	if len(matches) == 0 {
		return "", 0, false
	}

	insert := commonPrefix(matches)
	if len(matches) == 1 && !strings.HasSuffix(insert, "/") {
		insert += " "
	}
	if insert == word && len(matches) > 1 {
		// Nothing more to add: show the options above the prompt.
		sort.Strings(matches)
		fmt.Fprintln(t, strings.Join(matches, "  "))
		return "", 0, false
	}
	newLine := line[:wordStart] + insert + line[pos:]
	return newLine, wordStart + len(insert), true
}

func loadGitCommands() []string {
	out := gitOut("--list-cmds=list-mainporcelain,others,alias,nohelpers")
	if out == "" { // git older than 2.18
		return strings.Fields("add bisect branch checkout cherry-pick clone commit diff fetch " +
			"grep init log merge mv pull push rebase reset restore revert rm show stash status switch tag")
	}
	return strings.Fields(out)
}

func gitRefs() []string {
	refs := strings.Fields(gitOut("for-each-ref", "--format=%(refname:short)",
		"refs/heads", "refs/tags", "refs/remotes"))
	refs = append(refs, strings.Fields(gitOut("remote"))...)
	return append(refs, "HEAD")
}

// filePaths lists entries in the directory part of word, e.g. "src/ma" -> "src/main.go".
func filePaths(word string) []string {
	dir, prefix := filepath.Split(word)
	entries, err := os.ReadDir(expandHome(orDot(dir)))
	if err != nil {
		return nil
	}
	var out []string
	for _, e := range entries {
		name := e.Name()
		if strings.HasPrefix(name, ".") && !strings.HasPrefix(prefix, ".") {
			continue // hide dotfiles unless asked
		}
		if e.IsDir() {
			name += "/"
		}
		out = append(out, dir+name)
	}
	return out
}

func orDot(dir string) string {
	if dir == "" {
		return "."
	}
	return dir
}

func uniqueMatches(candidates []string, prefix string) []string {
	seen := map[string]bool{}
	var out []string
	for _, c := range candidates {
		if strings.HasPrefix(c, prefix) && !seen[c] {
			seen[c] = true
			out = append(out, c)
		}
	}
	return out
}

func commonPrefix(words []string) string {
	p := words[0]
	for _, w := range words[1:] {
		for !strings.HasPrefix(w, p) {
			p = p[:len(p)-1]
		}
	}
	return p
}

// ---------- history (implements term.History, persisted to disk) ----------

type history struct {
	lines    []string // oldest first
	file     *os.File
	skipNext bool
}

func historyPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".gitsh_history")
}

func loadHistory() *history {
	h := &history{}
	if data, err := os.ReadFile(historyPath()); err == nil {
		for _, l := range strings.Split(string(data), "\n") {
			if l != "" {
				h.lines = append(h.lines, l)
			}
		}
	}
	if len(h.lines) > 1000 {
		h.lines = h.lines[len(h.lines)-1000:]
	}
	h.file, _ = os.OpenFile(historyPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	return h
}

func (h *history) Add(line string) {
	if strings.TrimSpace(line) == "" || (len(h.lines) > 0 && h.lines[len(h.lines)-1] == line) {
		h.skipNext = true
		return
	}
	h.lines = append(h.lines, line)
	if h.file != nil && !strings.HasSuffix(line, "^C") {
		fmt.Fprintln(h.file, line)
	}
}

// dropLast removes a cancelled (Ctrl-C) line from in-memory history.
func (h *history) dropLast() {
	if !h.skipNext && len(h.lines) > 0 {
		h.lines = h.lines[:len(h.lines)-1]
	}
}

func (h *history) Len() int        { return len(h.lines) }
func (h *history) At(i int) string { return h.lines[len(h.lines)-1-i] }

// ---------- Ctrl-C handling ----------

// x/term treats Ctrl-C like Ctrl-D (it ends input). We want Ctrl-C to just
// cancel the current line, so we rewrite it as a private key + Enter. The
// completion callback sees ctrlCMarker, marks the line cancelled, and the
// Enter submits it so the main loop can discard it.
const ctrlCMarker = 0x1c

type ctrlCReader struct {
	r       io.Reader
	pending []byte
}

func (c *ctrlCReader) Read(p []byte) (int, error) {
	if len(c.pending) == 0 {
		buf := make([]byte, len(p))
		n, err := c.r.Read(buf)
		for _, b := range buf[:n] {
			if b == 3 {
				c.pending = append(c.pending, ctrlCMarker, '\r')
			} else {
				c.pending = append(c.pending, b)
			}
		}
		if len(c.pending) == 0 {
			return 0, err
		}
	}
	n := copy(p, c.pending)
	c.pending = c.pending[n:]
	return n, nil
}
