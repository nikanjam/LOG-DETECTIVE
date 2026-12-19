package hostinfo

import (
	"bufio"
	"os"
	"strings"
)

type Info struct {
	Hostname     string
	BootID       string
	Distribution string
	VersionID    string
	Systemd      bool
}

func Collect(overrideHostname string) (Info, error) {
	host := overrideHostname
	if host == "" {
		h, err := os.Hostname()
		if err != nil {
			return Info{}, err
		}
		host = h
	}
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	dist, ver := readOSRelease()
	return Info{
		Hostname:     host,
		BootID:       strings.TrimSpace(string(boot)),
		Distribution: dist,
		VersionID:    ver,
		Systemd:      isSystemd(),
	}, nil
}

func readOSRelease() (string, string) {
	f, err := os.Open("/etc/os-release")
	if err != nil {
		return "unknown", ""
	}
	defer f.Close()
	var id, ver string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := sc.Text()
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		val = strings.Trim(val, `"`)
		switch key {
		case "ID":
			id = val
		case "VERSION_ID":
			ver = val
		}
	}
	if id == "" {
		id = "unknown"
	}
	return id, ver
}

func isSystemd() bool {
	_, err := os.Stat("/run/systemd/system")
	return err == nil
}
