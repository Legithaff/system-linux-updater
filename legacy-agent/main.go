package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

type Status struct {
	OSPrettyName string            `json:"os_pretty_name"`
	OSID         string            `json:"os_id"`
	InContainer  bool              `json:"in_container"`
	Pkexec       bool              `json:"pkexec"`
	Managers     map[string]bool   `json:"managers"`
}

func hasCmd(name string) bool {
	_, err := exec.LookPath(name)
	return err == nil
}

func inContainer(osRelease string) bool {
	if _, err := os.Stat("/.dockerenv"); err == nil {
		return true
	}
	if _, err := os.Stat("/run/.containerenv"); err == nil {
		return true
	}
	return strings.Contains(osRelease, `VARIANT_ID="container"`) || strings.Contains(osRelease, `VARIANT="Container Image"`)
}

func parseOSRelease(raw string) (prettyName, id string) {
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "PRETTY_NAME=") {
			prettyName = strings.Trim(strings.TrimPrefix(line, "PRETTY_NAME="), `"`)
		} else if strings.HasPrefix(line, "ID=") {
			id = strings.Trim(strings.TrimPrefix(line, "ID="), `"`)
		}
	}
	return prettyName, id
}

func main() {
	jsonOut := flag.Bool("json", false, "output status as JSON")
	flag.Parse()

	rawOS := ""
	if data, err := os.ReadFile("/etc/os-release"); err == nil {
		rawOS = string(data)
	}
	prettyName, osID := parseOSRelease(rawOS)

	managers := map[string]bool{
		"apt-get": hasCmd("apt-get"),
		"dnf":     hasCmd("dnf"),
		"zypper":  hasCmd("zypper"),
		"pacman":  hasCmd("pacman"),
	}

	status := Status{
		OSPrettyName: prettyName,
		OSID:         osID,
		InContainer:  inContainer(rawOS),
		Pkexec:       hasCmd("pkexec"),
		Managers:     managers,
	}

	if *jsonOut {
		enc, _ := json.MarshalIndent(status, "", "  ")
		fmt.Println(string(enc))
		return
	}

	fmt.Println("=== System Updater Legacy Connector ===")
	if rawOS != "" {
		fmt.Println("OS info:\n" + rawOS)
	}
	for _, m := range []string{"apt-get", "dnf", "zypper", "pacman"} {
		fmt.Printf("Manager %-10s: %v\n", m, managers[m])
	}
	fmt.Printf("pkexec available : %v\n", status.Pkexec)
	fmt.Printf("in container     : %v\n", status.InContainer)
}
