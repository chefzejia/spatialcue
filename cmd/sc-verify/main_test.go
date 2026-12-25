package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/chefzejia/spatialcue/internal/core"
)

func TestPackAndCheckAndBrokenByHand(t *testing.T) {
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	if err := os.MkdirAll(filepath.Join(srcDir, "scenes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "scenes", "main.pck"), []byte("cartridge-bytes-payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "audio.ogg"), []byte("audio-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}

	metaPath := filepath.Join(tmp, "meta.json")
	meta := `{
  "experienceId": "exp_test",
  "releaseId": "rel_1",
  "title": "Test Pack",
  "runtime": {"runtimeKind": "sample_rt", "runtimeVersion": "abi-1"},
  "entrypoint": "scenes/main.pck",
  "interactionModel": "interactive",
  "nominalDurationSeconds": 120,
  "spaceRequirement": {
    "minWidthM": 2.0,
    "minDepthM": 2.0,
    "anchorRequirement": "local_stage",
    "minPlayers": 1,
    "maxPlayers": 2
  }
}`
	if err := os.WriteFile(metaPath, []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	casDir := filepath.Join(tmp, "cas")

	var packOut bytes.Buffer
	if err := run([]string{"pack", "--dir", srcDir, "--meta", metaPath, "--out", casDir, "--max-bytes", "1024"}, &packOut); err != nil {
		t.Fatalf("pack failed: %v", err)
	}
	var summary struct {
		ManifestHash string `json:"manifestHash"`
		ManifestPath string `json:"manifestPath"`
		BlobCount    int    `json:"blobCount"`
	}
	if err := json.Unmarshal(packOut.Bytes(), &summary); err != nil {
		t.Fatalf("parse summary: %v", err)
	}
	if summary.BlobCount != 2 || !core.IsSHA256(summary.ManifestHash) {
		t.Fatalf("unexpected pack summary: %+v", summary)
	}

	var checkOut bytes.Buffer
	if err := run([]string{"check", "--manifest", summary.ManifestPath, "--cas", casDir, "--max-bytes", "1024"}, &checkOut); err != nil {
		t.Fatalf("check failed: %v", err)
	}

	// Negative 1: exceeding external --max-bytes policy fails both pack and check.
	if err := run([]string{"pack", "--dir", srcDir, "--meta", metaPath, "--out", filepath.Join(tmp, "cas2"), "--max-bytes", "10"}, &bytes.Buffer{}); err == nil {
		t.Fatal("pack exceeding --max-bytes unexpectedly passed")
	}
	if err := run([]string{"check", "--manifest", summary.ManifestPath, "--cas", casDir, "--max-bytes", "10"}, &bytes.Buffer{}); err == nil {
		t.Fatal("check exceeding --max-bytes unexpectedly passed")
	}

	// Negative 2: tampered manifest entrypoint fails check.
	rawManifest, err := os.ReadFile(summary.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var manifest core.CartridgeManifest
	if err := json.Unmarshal(rawManifest, &manifest); err != nil {
		t.Fatal(err)
	}
	tamperedManifest := manifest
	tamperedManifest.Cartridge.Entrypoint = "audio.ogg"
	tamperedPath := filepath.Join(tmp, "tampered.json")
	tb, _ := json.Marshal(tamperedManifest)
	if err := os.WriteFile(tamperedPath, tb, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"check", "--manifest", tamperedPath, "--cas", casDir}, &bytes.Buffer{}); err == nil {
		t.Fatal("tampered manifest entrypoint unexpectedly passed")
	}

	// Negative 3: tampered CAS blob bytes fails check.
	blobHex := strings.TrimPrefix(manifest.Cartridge.Assets[0].SHA256, "sha256:")
	blobPath := filepath.Join(casDir, "blobs", "sha256", blobHex)
	origBytes, err := os.ReadFile(blobPath)
	if err != nil {
		t.Fatal(err)
	}
	corrupted := append([]byte(nil), origBytes...)
	corrupted[0] ^= 0xFF
	if err := os.WriteFile(blobPath, corrupted, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"check", "--manifest", summary.ManifestPath, "--cas", casDir}, &bytes.Buffer{}); err == nil {
		t.Fatal("tampered CAS blob unexpectedly passed")
	}
}

func TestPackAndCheckLocalizedCartridge(t *testing.T) {
	tmp := t.TempDir()
	srcDir := filepath.Join(tmp, "src")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "main.pck"), []byte("payload"), 0o644); err != nil {
		t.Fatal(err)
	}
	metaPath := filepath.Join(tmp, "meta.json")
	meta := `{
  "experienceId": "exp_i18n",
  "releaseId": "rel_1",
  "title": "Localized Demo",
  "supportedLocales": ["zh-CN", "en"],
  "localizedTitles": {"zh-CN": "多语言示例", "en": "Localized Demo"},
  "runtime": {"runtimeKind": "sample_rt", "runtimeVersion": "abi-1"},
  "entrypoint": "main.pck",
  "interactionModel": "interactive",
  "nominalDurationSeconds": 60,
  "spaceRequirement": {
    "minWidthM": 2.0,
    "minDepthM": 2.0,
    "anchorRequirement": "local_stage",
    "minPlayers": 1,
    "maxPlayers": 2
  }
}`
	if err := os.WriteFile(metaPath, []byte(meta), 0o644); err != nil {
		t.Fatal(err)
	}
	casDir := filepath.Join(tmp, "cas")
	var packOut bytes.Buffer
	if err := run([]string{"pack", "--dir", srcDir, "--meta", metaPath, "--out", casDir}, &packOut); err != nil {
		t.Fatalf("pack localized failed: %v", err)
	}
	var summary struct {
		ManifestPath string `json:"manifestPath"`
	}
	if err := json.Unmarshal(packOut.Bytes(), &summary); err != nil {
		t.Fatal(err)
	}
	if err := run([]string{"check", "--manifest", summary.ManifestPath, "--cas", casDir}, &bytes.Buffer{}); err != nil {
		t.Fatalf("check localized failed: %v", err)
	}
	raw, err := os.ReadFile(summary.ManifestPath)
	if err != nil {
		t.Fatal(err)
	}
	var m core.CartridgeManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Cartridge.SupportedLocales) != 2 || m.Cartridge.LocalizedTitles["zh-CN"] != "多语言示例" {
		t.Fatalf("unexpected localized manifest fields: %+v", m.Cartridge)
	}
}
