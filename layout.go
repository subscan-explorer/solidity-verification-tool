package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

var release = regexp.MustCompile(`^v0[.]8[.][0-9]{1,2}[+]commit[.][0-9a-f]{8}$`)
var layoutSlots = make(chan struct{}, 2)

type layoutRequest struct {
	CompilerVersion string `json:"compilerVersion"`
	ContractName    string `json:"contractName"`
	SourceCode      string `json:"sourceCode"`
	Settings        struct {
		CompilationTarget map[string]string `json:"compilationTarget"`
		Remappings        []string          `json:"remappings"`
		EVMVersion        string            `json:"evmVersion"`
		ReviveVersion     string            `json:"revive_version"`
	} `json:"settings"`
}

type layoutResponse struct {
	StorageLayout json.RawMessage `json:"storageLayout"`
}

// Only the historical path compiles without a chain lookup. Never treat
// this result as proof of verification or return a verification status.
func storageLayoutHandler(w http.ResponseWriter, r *http.Request) {
	select {
	case layoutSlots <- struct{}{}:
		defer func() { <-layoutSlots }()
	default:
		http.Error(w, "layout compiler busy", http.StatusServiceUnavailable)
		return
	}
	var req layoutRequest
	r.Body = http.MaxBytesReader(w, r.Body, 6<<20)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid layout request", http.StatusBadRequest)
		return
	}
	req.CompilerVersion = "v" + strings.TrimPrefix(req.CompilerVersion, "v")
	if !release.MatchString(req.CompilerVersion) || req.ContractName == "" || len(req.ContractName) > 255 ||
		req.SourceCode == "" || len(req.SourceCode) > 2<<20 || req.Settings.ReviveVersion != "" {
		http.Error(w, "unsupported Solidity input", http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 45*time.Second)
	defer cancel()
	data, err := req.compile(ctx)
	if err != nil {
		http.Error(w, "storage layout unavailable", http.StatusUnprocessableEntity)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(layoutResponse{StorageLayout: data}); err != nil {
		return
	}
}

const maxOutput = 512 << 10

type limitedOutput struct{ buf bytes.Buffer }

func (b *limitedOutput) Write(p []byte) (int, error) {
	if len(p) > maxOutput-b.buf.Len() {
		return 0, errors.New("oversized solc output")
	}
	return b.buf.Write(p)
}

func (req *layoutRequest) compile(ctx context.Context) (json.RawMessage, error) {
	name, source, version, config := req.ContractName, req.SourceCode, req.CompilerVersion, req.Settings
	file := ""
	if p, n, ok := strings.Cut(name, ":"); ok {
		file, name = p, n
	}
	for path, target := range config.CompilationTarget {
		if target == name {
			if file != "" && file != path {
				return nil, errors.New("conflicting compilation targets")
			}
			file = path
		}
	}
	files := make(map[string]string)
	if strings.HasPrefix(strings.TrimSpace(source), "{") {
		if err := json.Unmarshal([]byte(source), &files); err != nil {
			return nil, fmt.Errorf("read verified sources: %w", err)
		}
	} else {
		if file == "" {
			file = name + ".sol"
		}
		files[file] = source
	}
	if len(files) > 1024 || len(files) == 0 {
		return nil, errors.New("invalid source count")
	}
	sources := make(map[string]map[string]string, len(files))
	for path, content := range files {
		sources[path] = map[string]string{"content": content}
	}
	// Do not forward user-controlled output requests, URLs or import callbacks.
	opts := map[string]any{"outputSelection": map[string]map[string][]string{"*": {name: {"storageLayout"}}}}
	if len(config.Remappings) == 0 {
		config.Remappings = sourceRemappings(files)
	}
	if len(config.Remappings) > 0 {
		opts["remappings"] = config.Remappings
	}
	if config.EVMVersion != "" && config.EVMVersion != "default" {
		opts["evmVersion"] = config.EVMVersion
	}
	input, err := json.Marshal(map[string]any{"language": "Solidity", "sources": sources, "settings": opts})
	if err != nil {
		return nil, fmt.Errorf("encode layout input: %w", err)
	}
	args := []string{"--no-import-callback"}
	if version == "v0.8.19+commit.7dd6d404" {
		// This release predates --no-import-callback. Only accept flattened
		// sources and confine path resolution to an empty directory.
		if len(files) != 1 || len(config.Remappings) > 0 || strings.Contains(source, "import") {
			return nil, errors.New("legacy solc requires a flattened source")
		}
		dir, err := os.MkdirTemp("", "layout-")
		if err != nil {
			return nil, fmt.Errorf("create empty import root: %w", err)
		}
		defer os.Remove(dir)
		args = []string{"--base-path", dir}
	}
	if err := SolcManagerInstance.ensureVersion(ctx, version); err != nil {
		return nil, fmt.Errorf("prepare compiler: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var stdout limitedOutput
	if err := runSolc(ctx, version, string(input), &stdout, args...); err != nil {
		return nil, err
	}
	var result SolcOutput
	if err := json.Unmarshal(stdout.buf.Bytes(), &result); err != nil {
		return nil, fmt.Errorf("decode layout output: %w", err)
	}
	for _, msg := range result.Errors {
		if msg.Severity == "error" {
			return nil, errors.New("solc rejected layout input")
		}
	}
	var selected json.RawMessage
	for path, contracts := range result.Contracts {
		if file != "" && path != file {
			continue
		}
		if l := contracts[name].StorageLayout; len(l) > 0 {
			if selected != nil {
				return nil, errors.New("ambiguous contract name")
			}
			selected = l
		}
	}
	if len(selected) == 0 || string(selected) == "null" {
		return nil, errors.New("missing contract layout")
	}
	return selected, nil
}

// Some explorer imports preserve the dependency tree but omit remappings.
// Restore package paths only for files present in the verified source bundle.
// Never override an existing path or choose between multiple candidates.
func sourceRemappings(files map[string]string) []string {
	aliases := make(map[string]string)
	add := func(alias, path string) {
		if _, exists := files[alias]; exists {
			return
		}
		if old, exists := aliases[alias]; exists && old != path {
			aliases[alias] = ""
		} else {
			aliases[alias] = path
		}
	}
	for path := range files {
		if p, ok := strings.CutPrefix(path, "node_modules/"); ok {
			add(p, path)
			if pkg, tail, ok := strings.Cut(p, "/contracts/"); ok && strings.Count(pkg, "/") == 1 {
				add(pkg+"/"+tail, path)
			}
		} else if p, ok := strings.CutPrefix(path, "npm/"); ok {
			if at := strings.LastIndexByte(p, '@'); at > 0 {
				if _, tail, ok := strings.Cut(p[at:], "/"); ok {
					add(p[:at]+"/"+tail, path)
				}
			}
		} else if p, ok := strings.CutPrefix(path, "lib/"); ok {
			if pkg, tail, ok := strings.Cut(p, "/contracts/"); ok {
				add("@"+strings.TrimSuffix(pkg, "-contracts")+"/contracts/"+tail, path)
				if rest, ok := strings.CutPrefix(tail, "src/"); ok {
					add("@"+pkg+"/"+rest, path)
				}
			}
		}
	}
	var out []string
	for alias, path := range aliases {
		if path != "" && !strings.ContainsAny(path, "=:") {
			out = append(out, alias+"="+path)
		}
	}
	slices.Sort(out)
	return out
}
