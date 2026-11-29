package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	defaultRepoOwner = "eThaffu"
	defaultRepoName  = "system-linux-updater"
	defaultVersion   = "1.0.0"
)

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

func runGH(args ...string) error {
	cmd := exec.Command("gh", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	cmd.Stdin = os.Stdin
	return cmd.Run()
}

func collectUploadFiles(target string) ([]string, error) {
	info, err := os.Stat(target)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return []string{target}, nil
	}
	entries, err := os.ReadDir(target)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, e := range entries {
		if !e.IsDir() {
			files = append(files, filepath.Join(target, e.Name()))
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no files found in directory %s", target)
	}
	return files, nil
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
		args := []string{"release", "upload", tag, "--repo", *repoFlag, "--clobber"}
		args = append(args, files...)
		if err := runGH(args...); err != nil {
			fmt.Fprintln(os.Stderr, "[RELEASE UPLOAD FAIL]", err)
			os.Exit(1)
		}
		fmt.Printf("[RELEASE UPLOAD OK] Uploaded %d file(s) to %s\n", len(files), tag)
	}
}
