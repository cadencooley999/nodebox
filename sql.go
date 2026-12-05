package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// The sqlite console drives the system `sqlite3` program instead of linking a
// database driver, so the binary stays CGO-free and cross-compiles anywhere.
// macOS ships it; on Linux it may need `apt install sqlite3`.

const maxSQLRows = 500

var (
	reWriteHead = regexp.MustCompile(`(?is)^\s*(insert|update|delete|replace|create|drop|alter|vacuum|reindex|begin|commit|rollback)\b`)
	reReadHead  = regexp.MustCompile(`(?is)^\s*(select|with|pragma|explain|values)\b`)
	reAttach    = regexp.MustCompile(`(?i)\b(attach|detach)\b`)
)

type sqlRequest struct {
	Path  string `json:"path"`
	Query string `json:"query"`
}

func (a *arkApp) sql(w http.ResponseWriter, r *http.Request) error {
	var req sqlRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, 200, map[string]any{"kind": "error", "error": "bad request"})
		return nil
	}
	target, err := resolvePath(a.root, req.Path)
	if err != nil {
		writeJSON(w, 200, map[string]any{"kind": "error", "error": err.Error()})
		return nil
	}
	name := filepath.Base(target)
	exts := []string{".db", ".sqlite", ".sqlite3"}
	if !hasExt(name, exts) {
		writeJSON(w, 200, map[string]any{"kind": "error", "error": "not a database file"})
		return nil
	}
	if st, err := os.Stat(target); err != nil || st.IsDir() {
		writeJSON(w, 200, map[string]any{"kind": "error", "error": "no such database"})
		return nil
	}
	query := strings.TrimSpace(req.Query)
	switch {
	case query == "":
		writeJSON(w, 200, map[string]any{"kind": "error", "error": "empty query"})
		return nil
	case len(query) > 100_000:
		writeJSON(w, 200, map[string]any{"kind": "error", "error": "query too long"})
		return nil
	case reAttach.MatchString(query):
		// ATTACH would reach files outside this database.
		writeJSON(w, 200, map[string]any{"kind": "error", "error": "attach/detach is not allowed here"})
		return nil
	}

	bin, lookErr := exec.LookPath("sqlite3")
	if lookErr != nil {
		writeJSON(w, 200, map[string]any{"kind": "error",
			"error": "the sqlite3 program is not installed (macOS has it by default; on Linux: apt install sqlite3)"})
		return nil
	}

	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()

	if reWriteHead.MatchString(query) {
		// .changes on makes the CLI report the affected row count per statement.
		script := ".bail on\n.changes on\n" + query + ";\n"
		cmd := exec.CommandContext(ctx, bin, target)
		cmd.Stdin = strings.NewReader(script)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(errb.String())
			if msg == "" {
				msg = err.Error()
			}
			writeJSON(w, 200, map[string]any{"kind": "error", "error": msg})
			return nil
		}
		changed := 0
		for _, line := range strings.Split(out.String(), "\n") {
			line = strings.TrimSpace(line)
			if strings.HasPrefix(line, "changes:") {
				if f := strings.Fields(line); len(f) >= 2 {
					if n, err := strconv.Atoi(f[1]); err == nil {
						changed = n
					}
				}
			}
		}
		writeJSON(w, 200, map[string]any{"kind": "write", "changed": changed})
		return nil
	}

	if !reReadHead.MatchString(query) {
		writeJSON(w, 200, map[string]any{"kind": "error",
			"error": "only single statements are supported; start with select, with, pragma, explain, insert, update or delete"})
		return nil
	}

	cmd := exec.CommandContext(ctx, bin, "-json", target, query)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = err.Error()
		}
		writeJSON(w, 200, map[string]any{"kind": "error", "error": msg})
		return nil
	}

	cols, rows, err := decodeSQLJSON(out.Bytes())
	if err != nil {
		writeJSON(w, 200, map[string]any{"kind": "error", "error": "could not read sqlite output: " + err.Error()})
		return nil
	}
	if len(rows) > maxSQLRows {
		rows = rows[:maxSQLRows]
	}
	writeJSON(w, 200, map[string]any{
		"kind":      "rows",
		"columns":   cols,
		"rows":      rows,
		"truncated": len(rows) == maxSQLRows,
		"changed":   0,
	})
	return nil
}

// decodeSQLJSON turns `sqlite3 -json` output into columns plus rows, keeping the
// column order that sqlite printed (a plain map[string]any would lose it).
func decodeSQLJSON(data []byte) ([]string, [][]any, error) {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return []string{}, [][]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	tok, err := dec.Token()
	if err != nil {
		return nil, nil, err
	}
	if d, ok := tok.(json.Delim); !ok || d != '[' {
		return nil, nil, fmt.Errorf("unexpected output")
	}
	var cols []string
	rows := [][]any{}
	for dec.More() {
		if _, err := dec.Token(); err != nil { // '{'
			return nil, nil, err
		}
		var keys []string
		vals := []any{}
		for dec.More() {
			kt, err := dec.Token()
			if err != nil {
				return nil, nil, err
			}
			key, _ := kt.(string)
			var v any
			if err := dec.Decode(&v); err != nil {
				return nil, nil, err
			}
			keys = append(keys, key)
			switch t := v.(type) {
			case nil:
				vals = append(vals, nil)
			case string:
				vals = append(vals, t)
			case float64:
				if t == float64(int64(t)) {
					vals = append(vals, strconv.FormatInt(int64(t), 10))
				} else {
					vals = append(vals, strconv.FormatFloat(t, 'g', -1, 64))
				}
			default:
				vals = append(vals, fmt.Sprint(t))
			}
		}
		if _, err := dec.Token(); err != nil { // '}'
			return nil, nil, err
		}
		if cols == nil {
			cols = keys
		}
		rows = append(rows, vals)
	}
	if cols == nil {
		cols = []string{}
	}
	return cols, rows, nil
}
