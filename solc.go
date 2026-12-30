package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"time"
	"verify-golang/util"
)

type SolcManager struct {
	versions sync.Map
	cacheDir string
}

var SolcManagerInstance *SolcManager

const staticDirName = "static"

func NewSolcManager() *SolcManager {
	// current code dir
	dir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	staticDir := filepath.Join(dir, staticDirName)
	return &SolcManager{cacheDir: staticDir}
}

// EnsureVersion makes an exact compiler version available in the local cache.
func (sm *SolcManager) EnsureVersion(version string) error {
	return sm.ensureVersion(context.Background(), version)
}

func (sm *SolcManager) ensureVersion(ctx context.Context, version string) error {
	if _, ok := sm.versions.Load(version); ok {
		return nil
	}

	versionDir := filepath.Join(sm.cacheDir, version)
	if _, err := os.Stat(versionDir); err == nil {
		sm.versions.Store(version, versionDir)
		return nil
	}

	util.Logger().Info(fmt.Sprintf("Start Downloading solc bin %s", version))
	if err := sm.downloadSolc(ctx, version); err != nil {
		return err
	}
	sm.versions.Store(version, versionDir)
	return nil
}

const (
	// github solc repo
	GithubSolcRepoLinux = "https://github.com/argotorg/solc-bin/raw/gh-pages/linux-amd64/solc-linux-amd64-"
	GithubSolcRepoMacos = "https://github.com/argotorg/solc-bin/raw/gh-pages/macosx-amd64/solc-macosx-amd64-"
)

// Only publish complete downloads. A concurrent layout request can share the
// compiler cache with verification while a new release is being installed.
func (sm *SolcManager) downloadSolc(ctx context.Context, version string) error {
	repo := GithubSolcRepoLinux
	if runtime.GOOS == "darwin" {
		repo = GithubSolcRepoMacos
	}
	// https://raw.githubusercontent.com/ethereum/solc-bin/refs/heads/gh-pages/macosx-amd64/solc-macosx-amd64-v0.3.6%2Bcommit.988fe5e5
	url := fmt.Sprintf("%s%s", repo, version)

	util.Logger().Info(fmt.Sprintf("Downloading solc from %s", url))
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fmt.Errorf("build compiler download: %w", err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return fmt.Errorf("download compiler: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download compiler: HTTP %d", resp.StatusCode)
	}
	out, err := os.CreateTemp(sm.cacheDir, ".solc-*")
	if err != nil {
		return fmt.Errorf("create compiler file: %w", err)
	}
	defer os.Remove(out.Name())
	const limit = 64 << 20
	n, copyErr := io.Copy(out, io.LimitReader(resp.Body, limit+1))
	closeErr := out.Close()
	if copyErr != nil {
		return fmt.Errorf("write compiler: %w", copyErr)
	}
	if closeErr != nil {
		return fmt.Errorf("close compiler: %w", closeErr)
	}
	if n == 0 || n > limit {
		return fmt.Errorf("invalid compiler size %d", n)
	}
	if err := os.Chmod(out.Name(), 0755); err != nil {
		return fmt.Errorf("mark compiler executable: %w", err)
	}
	if err := os.Rename(out.Name(), filepath.Join(sm.cacheDir, version)); err != nil {
		return fmt.Errorf("cache compiler: %w", err)
	}
	return nil
}
