package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Pattern lists are data, not code — the first capability pack (SPEC v0.6, L6).
// Defaults are embedded; ~/.fabi/patterns.json merges user entries on top.

//go:embed patterns.json
var defaultPatterns []byte

type patternSet struct {
	ExePatterns []string     `json:"exePatterns"`
	CmdPatterns []string     `json:"cmdPatterns"`
	ScriptHosts []string     `json:"scriptHosts"`
	Ports       []portTarget `json:"ports"`
	ScanDirs    []string     `json:"scanDirs"`
	ModelRoots  []string     `json:"modelRoots"`
	PkgAITools  []string     `json:"pkgAITools"`
	PkgRuntimes []string     `json:"pkgRuntimes"`
}

func normalizePatternSet(ps *patternSet) int {
	removed := 0
	cleanStrings := func(xs []string) []string {
		if len(xs) == 0 {
			return xs
		}
		out := make([]string, 0, len(xs))
		for _, x := range xs {
			if strings.TrimSpace(x) == "" {
				removed++
				continue
			}
			out = append(out, x)
		}
		return out
	}
	ps.ExePatterns = cleanStrings(ps.ExePatterns)
	ps.CmdPatterns = cleanStrings(ps.CmdPatterns)
	ps.ScriptHosts = cleanStrings(ps.ScriptHosts)
	ps.ScanDirs = cleanStrings(ps.ScanDirs)
	ps.ModelRoots = cleanStrings(ps.ModelRoots)
	ps.PkgAITools = cleanStrings(ps.PkgAITools)
	ps.PkgRuntimes = cleanStrings(ps.PkgRuntimes)
	if len(ps.Ports) > 0 {
		ports := make([]portTarget, 0, len(ps.Ports))
		for _, p := range ps.Ports {
			if p.Port < 1 || p.Port > 65535 || strings.TrimSpace(p.Name) == "" {
				removed++
				continue
			}
			ports = append(ports, p)
		}
		ps.Ports = ports
	}
	return removed
}

func warnInvalidPatternElements(source string, n int) {
	fmt.Fprintf(os.Stderr, "fabi: %s has %d invalid pattern element(s) — ignored\n", source, n)
}

var activePatterns *patternSet

func decodeUserPatternSet(b []byte, user *patternSet) error {
	if err := json.Unmarshal(b, user); err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(user)
}

func loadPatterns() *patternSet {
	if activePatterns != nil {
		return activePatterns
	}
	ps := &patternSet{}
	if err := json.Unmarshal(defaultPatterns, ps); err != nil {
		fmt.Fprintf(os.Stderr, "fabi: embedded patterns broken: %v\n", err)
	}
	// User override merges: user's entries append to defaults.
	// A malformed user file must not be silently ignored — L2:
	// report the gap, don't guess.
	dir, err := ledgerDir()
	if err == nil {
		path := filepath.Join(dir, "patterns.json")
		if b, err := os.ReadFile(path); err == nil {
			var user patternSet
			if err := decodeUserPatternSet(b, &user); err == nil {
				if n := normalizePatternSet(&user); n > 0 {
					warnInvalidPatternElements(path, n)
				}
				ps.ExePatterns = append(ps.ExePatterns, user.ExePatterns...)
				ps.CmdPatterns = append(ps.CmdPatterns, user.CmdPatterns...)
				ps.ScriptHosts = append(ps.ScriptHosts, user.ScriptHosts...)
				ps.Ports = append(ps.Ports, user.Ports...)
				ps.ScanDirs = append(ps.ScanDirs, user.ScanDirs...)
				ps.ModelRoots = append(ps.ModelRoots, user.ModelRoots...)
				ps.PkgAITools = append(ps.PkgAITools, user.PkgAITools...)
				ps.PkgRuntimes = append(ps.PkgRuntimes, user.PkgRuntimes...)
			} else {
				// Honest-eye: the user's patterns are broken — say so,
				// don't pretend the file doesn't exist.
				fmt.Fprintf(os.Stderr,
					"fabi: %s is malformed (%v) — user patterns ignored\n",
					path, err)
			}
		}
	}
	activePatterns = ps
	return ps
}

func readUserPatterns(path string) (patternSet, error) {
	var user patternSet
	b, err := os.ReadFile(path)
	if err != nil {
		return user, nil
	}
	if err := decodeUserPatternSet(b, &user); err != nil {
		return user, err
	}
	if n := normalizePatternSet(&user); n > 0 {
		warnInvalidPatternElements(path, n)
	}
	return user, nil
}

// runPattern — Marketplace seed: users extend detection through data,
// not code. `fabi pattern add <field> <value>` writes to
// ~/.fabi/patterns.json, which loadPatterns merges on next scan.
//
//	fields: exe | cmd | scripthost | dir | modelroot | pkgtool |
//	        pkgruntime | port (name:port e.g. "mysvc:9000")
func runPattern(args []string) error {
	installMode := len(args) == 2 && args[0] == "install"
	dir, err := ledgerDir()
	if err != nil {
		fmt.Println("fabi pattern:", err)
		if installMode {
			return err
		}
		return nil
	}
	path := filepath.Join(dir, "patterns.json")

	user, err := readUserPatterns(path)
	if err != nil {
		fmt.Fprintf(os.Stderr,
			"fabi: %s is malformed (%v) — refusing to overwrite user patterns\n",
			path, err)
		if installMode {
			return err
		}
		return nil
	}

	if len(args) == 0 || args[0] == "list" {
		if jsonOut {
			out, _ := json.MarshalIndent(user, "", "  ")
			fmt.Println(string(out))
			return nil
		}
		fmt.Println(tr("pattern.hdr"))
		fmt.Println("─────────────────────────────────────────────")
		empty := true
		show := func(name string, xs []string) {
			for _, x := range xs {
				fmt.Printf("  %-10s %s\n", name, x)
				empty = false
			}
		}
		show("exe", user.ExePatterns)
		show("cmd", user.CmdPatterns)
		show("scripthost", user.ScriptHosts)
		show("dir", user.ScanDirs)
		show("modelroot", user.ModelRoots)
		show("pkgtool", user.PkgAITools)
		show("pkgruntime", user.PkgRuntimes)
		for _, p := range user.Ports {
			fmt.Printf("  %-10s %s:%d\n", "port", p.Name, p.Port)
			empty = false
		}
		if empty {
			fmt.Println(tr("pattern.none"))
		}
		return nil
	}

	if installMode {
		return installPatternPack(args[1], path, &user)
	}

	if args[0] != "add" || len(args) != 3 {
		fmt.Println(tr("pattern.usage.add"))
		fmt.Println(tr("pattern.hint.install"))
		fmt.Println(tr("pattern.example1"))
		fmt.Println(tr("pattern.example2"))
		return nil
	}
	field, value := args[1], args[2]
	if err := addPatternField(&user, field, value); err != nil {
		fmt.Println("fabi pattern:", err)
		return nil
	}

	b, _ := json.MarshalIndent(user, "", "  ")
	if err := os.WriteFile(path, b, 0644); err != nil {
		fmt.Println("fabi pattern:", err)
		return nil
	}
	activePatterns = nil // reload on next use
	fmt.Println(trf("pattern.added", field, value))
	return nil
}

// installPatternPack fetches a community pattern pack (JSON with the
// same patternSet shape) and merges it into the user file. The real
// marketplace: detection knowledge shared as data, never code.
// Fetch via curl — present on all supported OSes, no TLS deps added.
func installPatternPack(url, path string, user *patternSet) error {
	if !strings.HasPrefix(url, "http://") && !strings.HasPrefix(url, "https://") {
		err := errors.New(tr("pattern.need.url"))
		fmt.Println(err)
		return err
	}
	out, err := exec.Command("curl", "-sfL", "--max-time", "15", url).Output()
	if err != nil {
		err = errors.New(trf("pattern.fetchfail", err))
		fmt.Println(err)
		return err
	}
	var pack patternSet
	if err := decodeUserPatternSet(out, &pack); err != nil {
		err = fmt.Errorf("%s: %w", tr("pattern.notpack"), err)
		fmt.Println(err)
		return err
	}
	if n := normalizePatternSet(&pack); n > 0 {
		warnInvalidPatternElements(url, n)
	}
	user.ExePatterns = append(user.ExePatterns, pack.ExePatterns...)
	user.CmdPatterns = append(user.CmdPatterns, pack.CmdPatterns...)
	user.ScriptHosts = append(user.ScriptHosts, pack.ScriptHosts...)
	user.Ports = append(user.Ports, pack.Ports...)
	user.ScanDirs = append(user.ScanDirs, pack.ScanDirs...)
	user.ModelRoots = append(user.ModelRoots, pack.ModelRoots...)
	user.PkgAITools = append(user.PkgAITools, pack.PkgAITools...)
	user.PkgRuntimes = append(user.PkgRuntimes, pack.PkgRuntimes...)

	n := len(pack.ExePatterns) + len(pack.CmdPatterns) + len(pack.ScriptHosts) +
		len(pack.Ports) + len(pack.ScanDirs) + len(pack.ModelRoots) +
		len(pack.PkgAITools) + len(pack.PkgRuntimes)
	if n == 0 {
		err := errors.New(tr("pattern.pacitempty"))
		fmt.Println(err)
		return err
	}
	b, _ := json.MarshalIndent(user, "", "  ")
	if err := os.WriteFile(path, b, 0644); err != nil {
		fmt.Println("fabi pattern install:", err)
		return err
	}
	activePatterns = nil
	fmt.Println(trf("pattern.packmerged", n))
	return nil
}
