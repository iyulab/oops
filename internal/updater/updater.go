package updater

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

const (
	GitHubRepo   = "iyulab/oops"
	GitHubAPIURL = "https://api.github.com/repos/" + GitHubRepo + "/releases/latest"

	// ChecksumsName is the release asset that lists the SHA-256 of the others.
	ChecksumsName = "SHA256SUMS"
)

// Release represents a GitHub release
type Release struct {
	TagName string  `json:"tag_name"`
	Assets  []Asset `json:"assets"`
	HTMLURL string  `json:"html_url"`
}

// Asset represents a release asset
type Asset struct {
	Name               string `json:"name"`
	BrowserDownloadURL string `json:"browser_download_url"`
}

// CheckForUpdate checks if a newer version is available
func CheckForUpdate(currentVersion string) (*Release, bool, error) {
	release, err := getLatestRelease()
	if err != nil {
		return nil, false, err
	}

	return release, isNewer(release.TagName, currentVersion), nil
}

// getLatestRelease fetches the latest release from GitHub
func getLatestRelease() (*Release, error) {
	req, err := http.NewRequest("GET", GitHubAPIURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github.v3+json")
	req.Header.Set("User-Agent", "oops-updater")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to check for updates: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == 404 {
		return nil, fmt.Errorf("no releases found")
	}

	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("GitHub API error: %s", resp.Status)
	}

	var release Release
	if err := json.NewDecoder(resp.Body).Decode(&release); err != nil {
		return nil, fmt.Errorf("failed to parse release info: %v", err)
	}

	return &release, nil
}

// GetAssetName returns the expected asset name for current OS/arch
func GetAssetName() string {
	os := runtime.GOOS
	arch := runtime.GOARCH

	var ext string
	if os == "windows" {
		ext = ".zip"
	} else {
		ext = ".tar.gz"
	}

	return fmt.Sprintf("oops-%s-%s%s", os, arch, ext)
}

// FindAsset finds the appropriate asset for current platform
func FindAsset(release *Release) *Asset {
	expectedName := GetAssetName()

	for _, asset := range release.Assets {
		if asset.Name == expectedName {
			return &asset
		}
	}

	// Try alternative naming
	altNames := []string{
		fmt.Sprintf("oops_%s_%s", runtime.GOOS, runtime.GOARCH),
		fmt.Sprintf("oops-%s-%s", runtime.GOOS, runtime.GOARCH),
	}

	for _, asset := range release.Assets {
		for _, alt := range altNames {
			if strings.Contains(asset.Name, alt) {
				return &asset
			}
		}
	}

	return nil
}

// DownloadAndInstall downloads the release's asset, checks it against the
// release's checksums and installs it in place of the running binary.
func DownloadAndInstall(release *Release, asset *Asset) error {
	// Get current executable path
	execPath, err := os.Executable()
	if err != nil {
		return fmt.Errorf("failed to get executable path: %v", err)
	}
	execPath, err = filepath.EvalSymlinks(execPath)
	if err != nil {
		return fmt.Errorf("failed to resolve executable path: %v", err)
	}

	return downloadAndInstall(release, asset, execPath)
}

func downloadAndInstall(release *Release, asset *Asset, execPath string) error {
	want, err := fetchChecksum(release, asset.Name)
	if err != nil {
		return err
	}

	// Download the asset
	resp, err := http.Get(asset.BrowserDownloadURL)
	if err != nil {
		return fmt.Errorf("failed to download update: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != 200 {
		return fmt.Errorf("download failed: %s", resp.Status)
	}

	// Create temp file
	tmpFile, err := os.CreateTemp("", "oops-update-*")
	if err != nil {
		return fmt.Errorf("failed to create temp file: %v", err)
	}
	defer os.Remove(tmpFile.Name())

	sum := sha256.New()
	_, err = io.Copy(io.MultiWriter(tmpFile, sum), resp.Body)
	if cerr := tmpFile.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return fmt.Errorf("failed to save update: %v", err)
	}
	if got := hex.EncodeToString(sum.Sum(nil)); got != want {
		return fmt.Errorf("%s does not match its checksum; nothing was installed", asset.Name)
	}

	// Extract the binary
	var newBinary string
	if strings.HasSuffix(asset.Name, ".zip") {
		newBinary, err = extractZip(tmpFile.Name())
	} else if strings.HasSuffix(asset.Name, ".tar.gz") {
		newBinary, err = extractTarGz(tmpFile.Name())
	} else {
		// Assume it's a direct binary
		newBinary = tmpFile.Name()
	}

	if err != nil {
		return fmt.Errorf("failed to extract update: %v", err)
	}
	defer os.Remove(newBinary)

	if err := replaceExecutable(newBinary, execPath); err != nil {
		return fmt.Errorf("failed to install update: %v", err)
	}
	return nil
}

// replaceExecutable puts the binary src in place of execPath, which may be
// running. The new file is written next to it and renamed over it: a running
// binary cannot be opened for writing on Linux, and an interrupted install
// leaves the old binary whole.
func replaceExecutable(src, execPath string) error {
	staged, err := os.CreateTemp(filepath.Dir(execPath), ".oops-new-*")
	if err != nil {
		return err
	}
	defer os.Remove(staged.Name()) // nothing is left to remove once renamed

	err = copyInto(staged, src)
	if cerr := staged.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	if err := os.Chmod(staged.Name(), 0o755); err != nil {
		return err
	}
	if runtime.GOOS != "windows" {
		return os.Rename(staged.Name(), execPath)
	}

	// Windows cannot rename over a running binary, but can move it away.
	oldPath := execPath + ".old"
	os.Remove(oldPath) // left by an earlier update
	if err := os.Rename(execPath, oldPath); err != nil {
		return fmt.Errorf("failed to back up the old version: %v", err)
	}
	if err := os.Rename(staged.Name(), execPath); err != nil {
		if rerr := os.Rename(oldPath, execPath); rerr != nil {
			return fmt.Errorf("%v; the old version is at %s", err, oldPath)
		}
		return err
	}
	os.Remove(oldPath) // fails while it is running; the next update removes it
	return nil
}

func copyInto(dst *os.File, src string) error {
	f, err := os.Open(src)
	if err != nil {
		return err
	}
	defer f.Close()
	if _, err := io.Copy(dst, f); err != nil {
		return err
	}
	return dst.Sync()
}

// fetchChecksum returns the SHA-256 that the release's checksum file lists for
// the named asset.
func fetchChecksum(release *Release, name string) (string, error) {
	url := ""
	for _, a := range release.Assets {
		if a.Name == ChecksumsName {
			url = a.BrowserDownloadURL
		}
	}
	if url == "" {
		return "", fmt.Errorf("the release has no %s to check the download against", ChecksumsName)
	}
	resp, err := http.Get(url)
	if err != nil {
		return "", fmt.Errorf("failed to download %s: %v", ChecksumsName, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return "", fmt.Errorf("failed to download %s: %s", ChecksumsName, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", fmt.Errorf("failed to download %s: %v", ChecksumsName, err)
	}
	for _, line := range strings.Split(string(body), "\n") {
		// "<hash>  <name>", or "<hash> *<name>" in binary mode
		f := strings.Fields(line)
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", fmt.Errorf("%s does not list %s", ChecksumsName, name)
}

func extractZip(zipPath string) (string, error) {
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer r.Close()

	for _, f := range r.File {
		if strings.Contains(f.Name, "oops") && !f.FileInfo().IsDir() {
			rc, err := f.Open()
			if err != nil {
				return "", err
			}
			defer rc.Close()

			tmpFile, err := os.CreateTemp("", "oops-binary-*")
			if err != nil {
				return "", err
			}

			if _, err := io.Copy(tmpFile, rc); err != nil {
				tmpFile.Close()
				return "", err
			}
			tmpFile.Close()

			return tmpFile.Name(), nil
		}
	}

	return "", fmt.Errorf("binary not found in archive")
}

func extractTarGz(tarGzPath string) (string, error) {
	f, err := os.Open(tarGzPath)
	if err != nil {
		return "", err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return "", err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)

	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}

		if strings.Contains(header.Name, "oops") && header.Typeflag == tar.TypeReg {
			tmpFile, err := os.CreateTemp("", "oops-binary-*")
			if err != nil {
				return "", err
			}

			if _, err := io.Copy(tmpFile, tr); err != nil {
				tmpFile.Close()
				return "", err
			}
			tmpFile.Close()

			return tmpFile.Name(), nil
		}
	}

	return "", fmt.Errorf("binary not found in archive")
}
