package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testVersion = "v0.8.30+commit.73712a01"
const testLayout = `{"storage":[{"label":"counter","slot":"0","offset":0,"type":"t_uint256"}],"types":{"t_uint256":{"label":"uint256","encoding":"inplace","numberOfBytes":"32"}}}`

func installLayoutCompiler(t *testing.T, output string) string {
	t.Helper()
	old := SolcManagerInstance
	t.Cleanup(func() { SolcManagerInstance = old })
	dir := t.TempDir()
	SolcManagerInstance = &SolcManager{cacheDir: dir}
	file := filepath.Join(dir, "inputs")
	shim := "#!/bin/sh\n/bin/cat >> '" + file + "'\necho >> '" + file + "'\necho '" + output + "'\n"
	if err := os.WriteFile(filepath.Join(dir, testVersion), []byte(shim), 0700); err != nil {
		t.Fatal(err)
	}
	return file
}

func TestVerifyIncludesMatchedStorageLayout(t *testing.T) {
	file := installLayoutCompiler(t, `{"contracts":{"Other.sol":{"Other":{"evm":{"deployedBytecode":{"object":"60"}}}},"Counter.sol":{"Counter":{"evm":{"deployedBytecode":{"object":"60016002"}},"storageLayout":`+testLayout+`}}}}`)
	rpc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, `{"result":"0x60016002"}`) }))
	defer rpc.Close()
	const chain = 939393
	chainGroup[chain] = ChainInfo{Rpc: []string{rpc.URL}}
	defer delete(chainGroup, chain)
	req := VerificationRequest{CompilerVersion: testVersion, Chain: chain, Address: "0x1111111111111111111111111111111111111111", Metadata: `{"language":"Solidity","sources":{"Counter.sol":{"content":"contract Counter { uint256 counter; }"},"Other.sol":{"content":"contract Other {}"}},"settings":{"compilationTarget":{"Other.sol":"Other"}}}`}
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	verificationHandler(w, httptest.NewRequest("POST", "/verify", bytes.NewReader(b)))
	var got struct {
		Status string          `json:"verified_status"`
		Name   string          `json:"contract_name"`
		Layout json.RawMessage `json:"storageLayout"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != "perfect" || got.Name != "Counter" || string(got.Layout) != testLayout {
		t.Fatalf("unexpected verify response: %s", w.Body.String())
	}
	input, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Count(input, []byte("\n")) != 1 || !strings.Contains(string(input), `"storageLayout"`) || !strings.Contains(string(input), `"evm.deployedBytecode"`) {
		t.Errorf("expected one compilation for layout and verification: %s", input)
	}
	pvm := SolcMetadata{ResolcVersion: "resolc"}
	if strings.Contains(pvm.String(), "storageLayout") {
		t.Error("unexpected EVM output for Revive")
	}
}

func TestHistoricalLayout(t *testing.T) {
	output := `{"contracts":{"a.sol":{"Counter":{"storageLayout":` + testLayout + `}},"b.sol":{"Counter":{"storageLayout":{"storage":[],"types":{}}}}}}`
	inputs := installLayoutCompiler(t, output)
	req := layoutRequest{CompilerVersion: testVersion, ContractName: "Counter", SourceCode: `{"a.sol":"contract Counter {uint counter;}","b.sol":"contract Counter {}"}`}
	run := func(code int) string {
		t.Helper()
		payload, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		w := httptest.NewRecorder()
		storageLayoutHandler(w, httptest.NewRequest("POST", "/storage-layout", bytes.NewReader(payload)))
		if w.Code != code {
			t.Fatalf("status %d, expected %d, body %s", w.Code, code, w.Body.String())
		}
		return w.Body.String()
	}
	run(http.StatusUnprocessableEntity)
	req.Settings.CompilationTarget = map[string]string{"a.sol": "Counter"}
	body := run(http.StatusOK)
	if strings.TrimSpace(body) != `{"storageLayout":`+testLayout+`}` {
		t.Fatalf("unexpected response %s", body)
	}
	data, err := os.ReadFile(inputs)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(data, []byte("bytecode")) || !bytes.Contains(data, []byte(`"Counter":["storageLayout"]`)) {
		t.Errorf("unexpected compiler input: %s", data)
	}
	req.SourceCode = "contract Counter{}"
	req.Settings.CompilationTarget = map[string]string{"b.sol": "Counter"}
	if !strings.Contains(run(http.StatusOK), `"storage":[]`) {
		t.Fatal("empty layout was lost")
	}
	req.Settings.ReviveVersion = "resolc"
	run(http.StatusBadRequest)
	req.Settings.ReviveVersion = ""
	req.CompilerVersion = "../solc"
	run(http.StatusBadRequest)
}

func TestSourceRemappings(t *testing.T) {
	want := []string{
		"@a/core/I.sol=node_modules/@a/core/contracts/I.sol",
		"@a/core/contracts/I.sol=node_modules/@a/core/contracts/I.sol",
		"@b/contracts/A.sol=npm/@b/contracts@5.6.1/A.sol",
		"@c/contracts/C.sol=lib/c-contracts/contracts/C.sol",
	}
	got := sourceRemappings(map[string]string{
		"node_modules/@a/core/contracts/I.sol": "",
		"npm/@b/contracts@5.6.1/A.sol":         "",
		"lib/c-contracts/contracts/C.sol":      "",
		"npm/@d/contracts@5.0/D.sol":           "",
		"npm/@d/contracts@6.0/D.sol":           "",
		"node_modules/existing/E.sol":          "",
		"existing/E.sol":                       "",
	})
	if !slices.Equal(want, got) {
		t.Fatalf("remappings: %v", got)
	}
}
