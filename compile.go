package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

type IMetadata interface {
	recompileContract(_ context.Context, version string) (*SolcOutput, error)
}

type SolcMetadata struct {
	Language string              `json:"language"`
	Sources  SourcesCode         `json:"sources"`
	Settings SolcMetadataSetting `json:"settings"`
	Output   *SolcMetadataOutput `json:"output,omitempty"`
	Compiler *map[string]string  `json:"compiler,omitempty"`
	Version  *float64            `json:"version,omitempty"`
	// ResolcVersion is used for pvm
	ResolcVersion string `json:"resolc_version,omitempty"`
}

// Format removes the compiler and version fields from the metadata
func (s *SolcMetadata) format() {
	s.Output = nil
	s.Compiler = nil
	s.Version = nil
	s.Settings.CompilationTarget = nil
	fields := []string{"abi", "evm.bytecode", "evm.deployedBytecode"}
	if s.ResolcVersion == "" {
		fields = append(fields, "storageLayout")
	}
	s.Settings.OutputSelection = map[string]map[string][]string{"*": {"*": fields}}
}

func (s *SolcMetadata) PickComplicationTarget() (string, string) {
	for k, v := range s.Settings.CompilationTarget {
		return k, v
	}
	return "", ""
}

func (s *SolcMetadata) String() string {
	s.format()
	b, _ := json.Marshal(s)
	return string(b)
}

type SourcesCode map[string]SolcSources

type SolcMetadataSetting struct {
	Remappings []string `json:"remappings,omitempty"`
	Optimizer  struct {
		Enabled bool `json:"enabled"`
		Runs    int  `json:"runs"`
	} `json:"optimizer"`
	EvmVersion        string                 `json:"evmVersion,omitempty"`
	EOFVersion        *int                   `json:"eofVersion,omitempty"`
	ViaIR             bool                   `json:"viaIR,omitempty"`
	Libraries         map[string]interface{} `json:"libraries,omitempty"`
	Metadata          map[string]interface{} `json:"metadata,omitempty"`
	CompilationTarget map[string]string      `json:"compilationTarget,omitempty"`
	OutputSelection   interface{}            `json:"outputSelection,omitempty"`
}

type SolcMetadataOutput struct {
	Abi                    []interface{} `json:"abi"`
	Devdoc                 interface{}   `json:"devdoc"`
	Userdoc                interface{}   `json:"userdoc"`
	CreationBytecodeLength int           `json:"creationBytecodeLength"` // custom, sourcify return
}

type SolcSources struct {
	Keccak256 string `json:"keccak256"`
	Content   string `json:"content"`
}

type SolcOutput struct {
	Contracts map[string]map[string]SolcContract `json:"contracts"`
	Errors    []struct {
		Component        string `json:"component"`
		ErrorCode        string `json:"errorCode"`
		FormattedMessage string `json:"formattedMessage"`
		Message          string `json:"message"`
		Severity         string `json:"severity"`
		SourceLocation   struct {
			End   int    `json:"end"`
			File  string `json:"file"`
			Start int    `json:"start"`
		} `json:"sourceLocation"`
		Type string `json:"type"`
	} `json:"errors"`
	ReviveVersion string `json:"revive_version,omitempty"` // pvm revive version
	ContractName  string
	CompileTarget string
}

type SolcContract struct {
	StorageLayout json.RawMessage `json:"storageLayout,omitempty"`
	Abi           []any           `json:"abi"`
	Evm           SolcEVMOutput   `json:"evm"`
	Metadata      any             `json:"metadata,omitempty"`
}

type SolcEVMOutput struct {
	Bytecode         SolcBytecode `json:"bytecode"`
	DeployedBytecode SolcBytecode `json:"deployedBytecode"`
}

type SolcBytecode struct {
	Object              string              `json:"object"`
	ImmutableReferences ImmutableReferences `json:"immutableReferences,omitempty"`
}

type ImmutableReferences map[string][]ImmutableReference

type ImmutableReference struct {
	Start  int `json:"start"`
	Length int `json:"length"`
}

func (s *SolcMetadata) recompileContract(ctx context.Context, version string) (*SolcOutput, error) {
	var result SolcOutput
	result.CompileTarget, result.ContractName = s.PickComplicationTarget()
	var stdout bytes.Buffer
	if err := runSolc(ctx, version, s.String(), &stdout); err != nil {
		return nil, err
	}
	if err := json.Unmarshal(stdout.Bytes(), &result); err != nil {
		return nil, fmt.Errorf("decode solc output: %w", err)
	}
	return &result, nil
}

func runSolc(ctx context.Context, version, input string, output io.Writer, flags ...string) error {
	path := filepath.Join(SolcManagerInstance.cacheDir, version)
	cmd := exec.CommandContext(ctx, path, append([]string{"--standard-json"}, flags...)...)
	cmd.Env = []string{}
	cmd.Stdin = strings.NewReader(input)
	cmd.Stdout = output
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("compile contract: %w", err)
	}
	return nil
}

func BytecodeWithoutMetadata(code string) string {
	if len(code) < 6 {
		return code
	}
	numericResult, err := strconv.ParseInt(code[len(code)-4:], 16, 64)
	if err != nil {
		return code
	}
	metadataSize := int((numericResult * 2) + 4)
	if metadataSize > len(code) {
		return code
	}
	return code[:len(code)-metadataSize]
}
