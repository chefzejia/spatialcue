package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/chefzejia/spatialcue/internal/core"
)

const defaultMaxPackageBytes int64 = 512 * 1024 * 1024

type packMeta struct {
	ExperienceID           string                `json:"experienceId"`
	ReleaseID              string                `json:"releaseId"`
	Title                  string                `json:"title"`
	SupportedLocales       []string              `json:"supportedLocales,omitempty"`
	LocalizedTitles        map[string]string     `json:"localizedTitles,omitempty"`
	Runtime                core.RuntimeTarget    `json:"runtime"`
	Entrypoint             string                `json:"entrypoint"`
	InteractionModel       string                `json:"interactionModel"`
	NominalDurationSeconds int                   `json:"nominalDurationSeconds"`
	SpaceRequirement       core.SpaceRequirement `json:"spaceRequirement"`
}

func run(args []string, stdout io.Writer) error {
	if len(args) == 0 {
		return errors.New("usage: sc-verify <pack|check> [flags]")
	}
	switch args[0] {
	case "pack":
		return runPack(args[1:], stdout)
	case "check":
		return runCheck(args[1:], stdout)
	default:
		return fmt.Errorf("unknown subcommand %q (expected pack or check)", args[0])
	}
}

func runPack(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("pack", flag.ContinueOnError)
	dir := flags.String("dir", "", "source content directory")
	metaPath := flags.String("meta", "", "cartridge metadata JSON file")
	outCAS := flags.String("out", "", "output CAS directory")
	maxBytes := flags.Int64("max-bytes", defaultMaxPackageBytes, "external max package size policy in bytes")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *dir == "" || *metaPath == "" || *outCAS == "" {
		return errors.New("pack requires --dir, --meta, and --out")
	}
	if *maxBytes <= 0 {
		return errors.New("--max-bytes must be > 0")
	}

	metaRaw, err := os.ReadFile(*metaPath)
	if err != nil {
		return fmt.Errorf("read meta: %w", err)
	}
	var meta packMeta
	if err := json.Unmarshal(metaRaw, &meta); err != nil {
		return fmt.Errorf("parse meta: %w", err)
	}

	srcRoot, err := filepath.EvalSymlinks(*dir)
	if err != nil {
		return fmt.Errorf("resolve --dir: %w", err)
	}

	type stagedBlob struct {
		blob   core.ContentBlob
		src    string
		hexSum string
	}
	var staged []stagedBlob
	var totalBytes int64
	err = filepath.WalkDir(srcRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == srcRoot {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlinks are forbidden in cartridge directory: %s", path)
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(srcRoot, path)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		if !core.IsSafeRelPath(relSlash) {
			return fmt.Errorf("unsafe relative path %q", relSlash)
		}
		size, hexSum, err := hashFile(path)
		if err != nil {
			return err
		}
		totalBytes += size
		if totalBytes > *maxBytes {
			return fmt.Errorf("package size %d exceeds --max-bytes policy %d", totalBytes, *maxBytes)
		}
		staged = append(staged, stagedBlob{
			blob: core.ContentBlob{
				Path:   relSlash,
				SHA256: "sha256:" + hexSum,
				Bytes:  size,
			},
			src:    path,
			hexSum: hexSum,
		})
		return nil
	})
	if err != nil {
		return err
	}
	if len(staged) == 0 {
		return errors.New("content directory contains no files")
	}

	sort.Slice(staged, func(i, j int) bool {
		return staged[i].blob.Path < staged[j].blob.Path
	})

	assets := make([]core.ContentBlob, len(staged))
	for i, s := range staged {
		assets[i] = s.blob
	}
	cartridge := core.ExperienceCartridge{
		ExperienceID:           meta.ExperienceID,
		ReleaseID:              meta.ReleaseID,
		Title:                  meta.Title,
		SupportedLocales:       meta.SupportedLocales,
		LocalizedTitles:        meta.LocalizedTitles,
		Runtime:                meta.Runtime,
		Entrypoint:             meta.Entrypoint,
		InteractionModel:       meta.InteractionModel,
		NominalDurationSeconds: meta.NominalDurationSeconds,
		SpaceRequirement:       meta.SpaceRequirement,
		Assets:                 assets,
	}
	mHash, err := core.ComputeManifestHash(cartridge)
	if err != nil {
		return err
	}
	cartridge.ManifestHash = mHash
	if err := core.ValidateCartridge(cartridge, *maxBytes); err != nil {
		return err
	}

	blobDir := filepath.Join(*outCAS, "blobs", "sha256")
	manifestDir := filepath.Join(*outCAS, "manifests")
	if err := os.MkdirAll(blobDir, 0o755); err != nil {
		return err
	}
	if err := os.MkdirAll(manifestDir, 0o755); err != nil {
		return err
	}
	for _, s := range staged {
		dst := filepath.Join(blobDir, s.hexSum)
		if err := copyFileAtomic(s.src, dst); err != nil {
			return fmt.Errorf("store blob %s: %w", s.hexSum, err)
		}
	}

	manifest := core.CartridgeManifest{
		SchemaVersion: "1.0",
		Cartridge:     cartridge,
	}
	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	manifestHex := strings.TrimPrefix(mHash, "sha256:")
	manifestOut := filepath.Join(manifestDir, manifestHex+".json")
	if err := writeFileAtomic(manifestOut, append(manifestBytes, '\n')); err != nil {
		return err
	}

	summary := map[string]any{
		"manifestHash": mHash,
		"manifestPath": manifestOut,
		"blobCount":    len(staged),
		"totalBytes":   totalBytes,
	}
	enc := json.NewEncoder(stdout)
	return enc.Encode(summary)
}

func runCheck(args []string, stdout io.Writer) error {
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	manifestPath := flags.String("manifest", "", "cartridge manifest JSON file")
	casDir := flags.String("cas", "", "CAS directory")
	maxBytes := flags.Int64("max-bytes", defaultMaxPackageBytes, "external max package size policy in bytes")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *manifestPath == "" || *casDir == "" {
		return errors.New("check requires --manifest and --cas")
	}
	if *maxBytes <= 0 {
		return errors.New("--max-bytes must be > 0")
	}

	raw, err := os.ReadFile(*manifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	var manifest core.CartridgeManifest
	if err := json.Unmarshal(raw, &manifest); err != nil {
		return fmt.Errorf("parse manifest: %w", err)
	}
	if manifest.SchemaVersion != "1.0" {
		return fmt.Errorf("unsupported schemaVersion %q", manifest.SchemaVersion)
	}
	if err := core.ValidateCartridge(manifest.Cartridge, *maxBytes); err != nil {
		return err
	}

	var totalBytes int64
	for _, a := range manifest.Cartridge.Assets {
		hexSum := strings.TrimPrefix(a.SHA256, "sha256:")
		blobPath := filepath.Join(*casDir, "blobs", "sha256", hexSum)
		gotBytes, gotHex, err := hashFile(blobPath)
		if err != nil {
			return fmt.Errorf("missing or unreadable blob %s (%s): %w", a.Path, a.SHA256, err)
		}
		if gotBytes != a.Bytes {
			return fmt.Errorf("blob size mismatch for %s: declared %d != actual %d", a.Path, a.Bytes, gotBytes)
		}
		if "sha256:"+gotHex != a.SHA256 {
			return fmt.Errorf("blob hash mismatch for %s: declared %s != actual sha256:%s", a.Path, a.SHA256, gotHex)
		}
		totalBytes += gotBytes
	}
	if totalBytes > *maxBytes {
		return fmt.Errorf("verified package size %d exceeds --max-bytes policy %d", totalBytes, *maxBytes)
	}

	summary := map[string]any{
		"status":       "ok",
		"manifestHash": manifest.Cartridge.ManifestHash,
		"blobCount":    len(manifest.Cartridge.Assets),
		"totalBytes":   totalBytes,
	}
	return json.NewEncoder(stdout).Encode(summary)
}

func hashFile(path string) (int64, string, error) {
	f, err := os.Open(path)
	if err != nil {
		return 0, "", err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return 0, "", err
	}
	return n, hex.EncodeToString(h.Sum(nil)), nil
}

func copyFileAtomic(src, dst string) error {
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".blob-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := io.Copy(tmp, in); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func writeFileAtomic(dst string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".manifest-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, dst); err != nil {
		return err
	}
	cleanup = false
	return nil
}

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "sc-verify: %v\n", err)
		os.Exit(1)
	}
}
