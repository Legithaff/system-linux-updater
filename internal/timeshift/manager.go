package timeshift

import (
	"bufio"
	"fmt"
	"os/exec"
	"regexp"
	"sort"
	"strings"
)

type Snapshot struct {
	Name string
}

// CreateSnapshot creates a new Timeshift snapshot and streams output line by line.
func CreateSnapshot(comment string, onLog func(string)) error {
	if strings.TrimSpace(comment) == "" {
		comment = "Automatic snapshot before update"
	}

	cmd := exec.Command("pkexec", "timeshift", "--create", "--comments", comment, "--tags", "D")
	return runStreaming(cmd, onLog)
}

// ListSnapshots zwraca nazwy migawek posortowane od najnowszej (YYYY-MM-DD_HH-MM-SS).
func ListSnapshots() ([]Snapshot, error) {
	out, err := exec.Command("pkexec", "timeshift", "--list").CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("failed to list snapshots: %w (%s)", err, strings.TrimSpace(string(out)))
	}

	re := regexp.MustCompile(`\b(\d{4}-\d{2}-\d{2}_\d{2}-\d{2}-\d{2})\b`)
	seen := make(map[string]bool)
	var snaps []Snapshot

	for _, line := range strings.Split(string(out), "\n") {
		match := re.FindStringSubmatch(line)
		if len(match) > 1 {
			name := match[1]
			if !seen[name] {
				seen[name] = true
				snaps = append(snaps, Snapshot{Name: name})
			}
		}
	}

	sort.Slice(snaps, func(i, j int) bool {
		return snaps[i].Name > snaps[j].Name
	})

	return snaps, nil
}

// KeepLatest removes older snapshots, keeping exactly keep latest ones (e.g. 2).
func KeepLatest(keep int, onLog func(string)) error {
	if keep < 1 {
		keep = 1
	}

	snaps, err := ListSnapshots()
	if err != nil {
		return err
	}

	if len(snaps) <= keep {
		if onLog != nil {
			onLog(fmt.Sprintf("Snapshot count (%d) is within limit (%d) — nothing to remove.", len(snaps), keep))
		}
		return nil
	}

	for _, snap := range snaps[keep:] {
		if onLog != nil {
			onLog(fmt.Sprintf("Removing older snapshot: %s", snap.Name))
		}
		cmd := exec.Command("pkexec", "timeshift", "--delete", "--snapshot", snap.Name)
		if err := runStreaming(cmd, onLog); err != nil {
			return fmt.Errorf("failed to remove snapshot %s: %w", snap.Name, err)
		}
	}

	return nil
}

func runStreaming(cmd *exec.Cmd, onLog func(string)) error {
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	cmd.Stderr = cmd.Stdout

	if err := cmd.Start(); err != nil {
		return err
	}

	scanner := bufio.NewScanner(stdout)
	for scanner.Scan() {
		if onLog != nil {
			onLog(scanner.Text())
		}
	}

	if err := scanner.Err(); err != nil {
		return err
	}

	return cmd.Wait()
}
