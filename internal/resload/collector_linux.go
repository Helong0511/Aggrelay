//go:build linux

package resload

import (
	"bufio"
	"os"
	"strconv"
	"strings"
)

func readHostCounters() (cpuTimes, cpuTimes, diskTimes, netTimes, float64, float64) {
	return readLinuxCPU(), readLinuxProc(), readLinuxDisk(), readLinuxNet(), readLinuxMem(), readLinuxRSS()
}

func readLinuxCPU() cpuTimes {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return cpuTimes{}
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	if !sc.Scan() {
		return cpuTimes{}
	}
	fields := strings.Fields(sc.Text())
	if len(fields) < 5 || fields[0] != "cpu" {
		return cpuTimes{}
	}
	var vals []uint64
	for _, f := range fields[1:] {
		n, _ := strconv.ParseUint(f, 10, 64)
		vals = append(vals, n)
	}
	var total uint64
	for _, n := range vals {
		total += n
	}
	idle := vals[3]
	if len(vals) > 4 {
		idle += vals[4]
	}
	return cpuTimes{idle: idle, total: total}
}

func readLinuxProc() cpuTimes {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return cpuTimes{}
	}
	text := string(b)
	idx := strings.LastIndex(text, ")")
	if idx < 0 || idx+2 >= len(text) {
		return cpuTimes{}
	}
	fields := strings.Fields(text[idx+2:])
	if len(fields) < 13 {
		return cpuTimes{}
	}
	utime, _ := strconv.ParseUint(fields[11], 10, 64)
	stime, _ := strconv.ParseUint(fields[12], 10, 64)
	// Linux 时钟滴答通常为 100Hz，换算到 100ns 单位以便共用百分比函数。
	ticks := utime + stime
	return cpuTimes{proc: ticks * 100000}
}

func readLinuxMem() float64 {
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0
	}
	defer f.Close()
	var total, avail float64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		n, _ := strconv.ParseFloat(fields[1], 64)
		switch fields[0] {
		case "MemTotal:":
			total = n
		case "MemAvailable:":
			avail = n
		}
	}
	if total <= 0 {
		return 0
	}
	return clampPercent((total - avail) * 100 / total)
}

func readLinuxRSS() float64 {
	b, err := os.ReadFile("/proc/self/statm")
	if err != nil {
		return 0
	}
	fields := strings.Fields(string(b))
	if len(fields) < 2 {
		return 0
	}
	pages, _ := strconv.ParseFloat(fields[1], 64)
	return pages * float64(os.Getpagesize()) / (1024 * 1024)
}

func readLinuxDisk() diskTimes {
	f, err := os.Open("/proc/diskstats")
	if err != nil {
		return diskTimes{}
	}
	defer f.Close()
	var busy, bytes uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 14 {
			continue
		}
		name := fields[2]
		if strings.HasPrefix(name, "loop") || strings.HasPrefix(name, "ram") {
			continue
		}
		readSectors, _ := strconv.ParseUint(fields[5], 10, 64)
		writeSectors, _ := strconv.ParseUint(fields[9], 10, 64)
		ioMs, _ := strconv.ParseUint(fields[12], 10, 64)
		busy += ioMs
		bytes += (readSectors + writeSectors) * 512
	}
	return diskTimes{busyMs: busy, bytes: bytes}
}

func readLinuxNet() netTimes {
	f, err := os.Open("/proc/net/dev")
	if err != nil {
		return netTimes{}
	}
	defer f.Close()
	var bytes uint64
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if !strings.Contains(line, ":") {
			continue
		}
		parts := strings.SplitN(line, ":", 2)
		name := strings.TrimSpace(parts[0])
		if name == "lo" {
			continue
		}
		fields := strings.Fields(parts[1])
		if len(fields) < 9 {
			continue
		}
		rx, _ := strconv.ParseUint(fields[0], 10, 64)
		tx, _ := strconv.ParseUint(fields[8], 10, 64)
		bytes += rx + tx
	}
	return netTimes{bytes: bytes}
}
