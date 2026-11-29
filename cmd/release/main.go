package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	defaultRepoOwner = "eThaffu"
	defaultRepoName  = "system-linux-updater"
	defaultVersion   = "1.0.0"
)

type uploadItem struct {
	path string
	size int64
}

func readVersion(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "VERSION"))
	if err != nil {
		return defaultVersion
	}
	v := strings.TrimPrefix(strings.TrimSpace(string(data)), "v")
	if v == "" {
		return defaultVersion
	}
	return v
}

func formatSize(bytes int64) string {
	const (
		kb = 1024
		mb = 1024 * kb
		gb = 1024 * mb
	)
	switch {
		case bytes >= gb:
			return fmt.Sprintf("%.2f GB", float64(bytes)/float64(gb))
		case bytes >= mb:
			return fmt.Sprintf("%.2f MB", float64(bytes)/float64(mb))
		case bytes >= kb:
			return fmt.Sprintf("%.1f KB", float64(bytes)/float64(kb))
		default:
			return fmt.Sprintf("%d B", bytes)
	}
}

func runGH(args ...string) error {
	cmd := exec.Command("gh", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func collectUploadFiles(target string) ([]uploadItem, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []uploadItem{{path: target, size: info.Size()}}, nil
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	var files []uploadItem
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		fullPath := filepath.Join(target, e.Name())
		fi, err := os.Stat(fullPath)
		if err != nil {
			return nil, err
		}
		files = append(files, uploadItem{path: fullPath, size: fi.Size()})
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no files found in directory %s", target)
	}
	return files, nil
}

func uploadFilesWithProgress(tag, repo string, files []uploadItem) error {
	var totalBytes int64
	for _, f := range files {
		totalBytes += f.size
	}

	fmt.Printf("[UPLOAD] Przygotowano %d plik(ów) (łącznie %s) dla wydania %s w %s.\n",
		   len(files), formatSize(totalBytes), tag, repo)
	for i, f := range files {
		fmt.Printf("  %d. %s (%s)\n", i+1, f.path, formatSize(f.size))
	}

	fmt.Printf("[UPLOAD] Łączenie z GitHubem i wysyłanie plików...\n")
	batchStart := time.Now()

	for i, f := range files {
		fileStart := time.Now()
		fmt.Printf("[UPLOAD %d/%d] Wysyłanie %s (%s)...\n", i+1, len(files), filepath.Base(f.path), formatSize(f.size))

		args := []string{"release", "upload", tag, f.path, "--repo", repo, "--clobber"}
		if err := runGH(args...); err != nil {
			elapsed := time.Since(fileStart).Round(10 * time.Millisecond)
			return fmt.Errorf("błąd wysyłania %s po %s: %w", filepath.Base(f.path), elapsed, err)
		}

		elapsed := time.Since(fileStart)
		secs := elapsed.Seconds()
		speedInfo := ""
		if secs > 0.05 {
			mbPerSec := (float64(f.size) / (1024 * 1024)) / secs
			speedInfo = fmt.Sprintf(", %.2f MB/s", mbPerSec)
		}
		fmt.Printf("[UPLOAD %d/%d OK] Wysłano %s w %s%s\n",
			   i+1, len(files), filepath.Base(f.path), elapsed.Round(10*time.Millisecond), speedInfo)
	}

	totalElapsed := time.Since(batchStart).Round(10 * time.Millisecond)
	fmt.Printf("[RELEASE UPLOAD OK] Wysłano %d plik(ów) (%s) do %s w łącznym czasie %s.\n",
		   len(files), formatSize(totalBytes), tag, totalElapsed)
	return nil
}

func printUsage() {
	fmt.Print(`slu-release helper (GitHub Releases via gh)

	USAGE:
	./slu-release [flags]

	FLAGS:
	--repo OWNER/NAME   Repository (default: eThaffu/system-linux-updater)
	--tag TAG           Release tag (default: v<VERSION> from VERSION file)
	--view              Show release details and uploaded assets
	--web               Open release in browser (with --view)
	--title TITLE       Release title (create / edit)
	--notes TEXT        Release notes text (create / edit)
	--notes-file PATH   File with release notes (create / edit)
	--draft             Mark release as draft
	--prerelease        Mark release as prerelease
	--edit              Edit existing release instead of creating a new one
	--upload PATH       Upload file or directory (e.g. dist) with --clobber
	--help, -h          Show this help message

	EXAMPLES:
	./slu-release --view
	./slu-release --tag v1.0.0 --view
	./slu-release --title "v1.0.0" --upload dist
	./slu-release --edit --notes "Updated release notes" --upload dist
	`)
}

func main() {
	helpFlag := flag.Bool("help", false, "Show help")
	shortHelpFlag := flag.Bool("h", false, "Show help")
	repoFlag := flag.String("repo", defaultRepoOwner+"/"+defaultRepoName, "Repository in owner/name format")
	tagFlag := flag.String("tag", "", "Release tag (default: v<VERSION> from VERSION file)")
	viewFlag := flag.Bool("view", false, "View release details and uploaded assets")
	webFlag := flag.Bool("web", false, "Open release in browser when viewing")
	titleFlag := flag.String("title", "", "Release title")
	notesFlag := flag.String("notes", "", "Release notes text")
	notesFileFlag := flag.String("notes-file", "", "Path to file with release notes")
	editFlag := flag.Bool("edit", false, "Edit an existing release instead of creating a new one")
	draftFlag := flag.Bool("draft", false, "Mark release as draft")
	prereleaseFlag := flag.Bool("prerelease", false, "Mark release as prerelease")
	uploadFlag := flag.String("upload", "", "File or directory (e.g. dist) to upload to the release")
	flag.Parse()

	if *helpFlag || *shortHelpFlag {
		printUsage()
		return
	}

	if _, err := exec.LookPath("gh"); err != nil {
		fmt.Fprintln(os.Stderr, "Error: 'gh' (GitHub CLI) is not installed.")
		os.Exit(1)
	}

	root, err := os.Getwd()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Error getting working directory:", err)
		os.Exit(1)
	}

	tag := strings.TrimSpace(*tagFlag)
	if tag == "" {
		tag = "v" + readVersion(root)
	} else if !strings.HasPrefix(tag, "v") {
		tag = "v" + tag
	}

	if *viewFlag {
		fmt.Printf("[VIEW] Pobieranie informacji o wydaniu %s (%s)...\n", tag, *repoFlag)
		args := []string{"release", "view", tag, "--repo", *repoFlag}
		if *webFlag {
			args = append(args, "--web")
		}
		if err := runGH(args...); err != nil {
			fmt.Fprintln(os.Stderr, "[RELEASE VIEW FAIL]", err)
			os.Exit(1)
		}
		if !*editFlag && *uploadFlag == "" && *titleFlag == "" && *notesFlag == "" && *notesFileFlag == "" {
			return
		}
	}

	if !*viewFlag && !*editFlag && *uploadFlag == "" {
		fmt.Printf("[CREATE] Tworzenie wydania %s w %s...\n", tag, *repoFlag)
		args := []string{"release", "create", tag, "--repo", *repoFlag}
		if *titleFlag != "" {
			args = append(args, "--title", *titleFlag)
		} else {
			args = append(args, "--title", tag)
		}
		if *notesFileFlag != "" {
			args = append(args, "--notes-file", *notesFileFlag)
		} else if *notesFlag != "" {
			args = append(args, "--notes", *notesFlag)
		} else {
			args = append(args, "--generate-notes")
		}
		if *draftFlag {
			args = append(args, "--draft")
		}
		if *prereleaseFlag {
			args = append(args, "--prerelease")
		}
		if err := runGH(args...); err != nil {
			fmt.Fprintln(os.Stderr, "[RELEASE CREATE FAIL]", err)
			os.Exit(1)
		}
		fmt.Println("[RELEASE CREATE OK]", tag)
	}

	if *editFlag {
		fmt.Printf("[EDIT] Aktualizowanie wydania %s w %s...\n", tag, *repoFlag)
		args := []string{"release", "edit", tag, "--repo", *repoFlag}
		hasEditField := false
		if *titleFlag != "" {
			args = append(args, "--title", *titleFlag)
			hasEditField = true
		}
		if *notesFileFlag != "" {
			args = append(args, "--notes-file", *notesFileFlag)
			hasEditField = true
		} else if *notesFlag != "" {
			args = append(args, "--notes", *notesFlag)
			hasEditField = true
		}
		if *draftFlag {
			args = append(args, "--draft=true")
			hasEditField = true
		}
		if *prereleaseFlag {
			args = append(args, "--prerelease=true")
			hasEditField = true
		}
		if !hasEditField {
			fmt.Fprintln(os.Stderr, "Error: --edit requires at least one of --title, --notes, --notes-file, --draft, or --prerelease.")
			os.Exit(1)
		}
		if err := runGH(args...); err != nil {
			fmt.Fprintln(os.Stderr, "[RELEASE EDIT FAIL]", err)
			os.Exit(1)
		}
		fmt.Println("[RELEASE EDIT OK]", tag)
	}

	if *uploadFlag != "" {
		files, err := collectUploadFiles(*uploadFlag)
		if err != nil {
			fmt.Fprintln(os.Stderr, "[RELEASE UPLOAD FAIL]", err)
			os.Exit(1)
		}
		if err := uploadFilesWithProgress(tag, *repoFlag, files); err != nil {
			fmt.Fprintln(os.Stderr, "[RELEASE UPLOAD FAIL]", err)
			os.Exit(1)
		}
	}
}
