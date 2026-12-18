//go:build !windows

package desktop

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

func discoverInstalledApps(ctx context.Context) ([]installedApp, error) {
	if runtime.GOOS != "darwin" {
		return nil, nil
	}
	roots := []string{"/Applications", "/System/Applications", "/System/Library/CoreServices/Finder.app"}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		roots = append(roots, filepath.Join(home, "Applications"))
	}
	var apps []installedApp
	for _, root := range roots {
		if strings.Contains(strings.ToLower(root), "trash") {
			continue
		}
		err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if err != nil || !entry.IsDir() {
				return nil
			}
			if strings.HasPrefix(entry.Name(), ".") || strings.Contains(strings.ToLower(path), "trash") {
				return fs.SkipDir
			}
			if !strings.EqualFold(filepath.Ext(path), ".app") {
				return nil
			}
			if appBundleAvailable(path) {
				name := strings.TrimSuffix(entry.Name(), filepath.Ext(path))
				apps = append(apps, installedApp{Name: name, Source: filepath.Dir(path), path: path})
			}
			// Never expose nested update tools or helper applications.
			return fs.SkipDir
		})
		if err != nil {
			return nil, err
		}
	}
	return apps, nil
}

func appBundleAvailable(path string) bool {
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() {
		return false
	}
	info, err = os.Stat(filepath.Join(path, "Contents", "Info.plist"))
	return err == nil && info.Mode().IsRegular()
}

func installedAppIcon(app installedApp) string {
	icon := darwinBundleIconPath(app.path)
	if icon == "" || strings.Contains(strings.ToLower(icon), "trash") {
		return ""
	}
	return encodeDarwinBundleIcon(icon)
}

func launchInstalledApp(ctx context.Context, app installedApp) error {
	if !appBundleAvailable(app.path) {
		return errors.New("systemAppUnavailable")
	}
	return exec.CommandContext(ctx, "/usr/bin/open", app.path).Run()
}
