package main

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SystemMemoryInfo holds system-wide memory statistics.
type SystemMemoryInfo struct {
	// TotalMemory is the total physical memory in bytes.
	TotalMemory uint64

	// FreeMemory is the completely unused memory in bytes.
	FreeMemory uint64

	// AvailableMemory is the memory available for new processes in bytes.
	AvailableMemory uint64

	// SwapTotal is the total swap space in bytes.
	SwapTotal uint64

	// SwapFree is the free swap space in bytes.
	SwapFree uint64
}

// MemoryReader defines all required methods for working with processes.
//
// It provides methods to read system memory information, get the list of processes,
// and read memory usage of a specific process.
type MemoryReader interface {
	// ReadSystemMemory reads system memory information.
	//
	// It returns a SystemMemoryInfo structure with information about system memory.
	// In case of an error, it returns a zero SystemMemoryInfo structure and an error description.
	// It collects information about total, free, and available system memory.
	ReadSystemMemory() (SystemMemoryInfo, error)

	// GetProcessList gets the list of processes.
	//
	// It returns a slice of PIDs of all active processes.
	// In case of an error, it returns nil and an error description.
	// It collects a list of all running processes in the system.
	GetProcessList() ([]int, error)

	// ReadProcessMemory reads memory of a specific process.
	//
	// It accepts a process PID.
	// It returns the amount of used resident memory in bytes.
	// In case of an error, it returns 0 and an error description.
	ReadProcessMemory(pid int) (uint64, error)
}

// ProcessInfo holds basic process information.
type ProcessInfo struct {
	// PID is the process identifier.
	PID int

	// Name is the process name.
	Name string

	// MemoryUsage is the amount of memory used in bytes.
	MemoryUsage uint64
}

// DarwinMemoryReader provides memory stats for macOS.
type DarwinMemoryReader struct{}

// GetProcessList returns all active PIDs on macOS.
func (d *DarwinMemoryReader) GetProcessList() ([]int, error) {
	cmd := exec.Command("ps", "-e", "-o pid=")

	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	b := bytes.Fields(out)
	pids := make([]int, 0, len(b))
	for i := 0; i < len(b); i++ {
		pid, err := strconv.Atoi(string(b[i]))
		if err != nil {
			return nil, err
		}
		pids = append(pids, pid)
	}

	return pids, nil
}

// ReadProcessMemory returns RSS of a process in bytes on macOS.
func (d *DarwinMemoryReader) ReadProcessMemory(pid int) (uint64, error) {

	cmd := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(pid))

	out, err := cmd.Output()
	if err != nil {
		return 0, err
	}

	memKB, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
	if err != nil {
		return 0, err
	}

	return memKB * 1024, nil
}

// ReadSystemMemory fetches system memory stats on macOS.
func (d *DarwinMemoryReader) ReadSystemMemory() (SystemMemoryInfo, error) {
	info := SystemMemoryInfo{}

	{
		out, err := exec.Command("sysctl", "-n", "hw.memsize").Output()
		if err != nil {
			return info, fmt.Errorf("sysctl -n hw.memsize: %w", err)
		}

		// Example:
		// 8589934592
		total, err := strconv.ParseUint(strings.TrimSpace(string(out)), 10, 64)
		if err != nil {
			return info, fmt.Errorf("parse hw.memsize: %w", err)
		}
		info.TotalMemory = total
	}

	{
		out, err := exec.Command("vm_stat").Output()
		if err != nil {
			return info, fmt.Errorf("vm_stat: %w", err)
		}

		// Sample output:
		// Mach Virtual Memory Statistics: (page size of 4096 bytes)
		//
		// Pages free:                     92020.
		// Pages active:                  147234.
		// Pages inactive:                131889.
		// Pages speculative:              48201.
		// Pages throttled:                    0.
		// Pages wired down:              103829.
		//
		//*output repeats 4 more times, capturing transient memory changes*
		lines := strings.Split(string(out), "\n")

		pageSize := uint64(4096)
		if len(lines) > 0 {
			if idx := strings.Index(lines[0], "page size of"); idx != -1 {
				strWithSize := lines[0][idx+len("page size of "):]
				words := strings.Fields(strWithSize)
				if len(words) > 0 {
					if v, err := strconv.ParseUint(words[0], 10, 64); err == nil {
						pageSize = v
					}
				}
			}
		}

		var pagesFree, pagesInactive, pagesSpeculative uint64

		for _, line := range lines[1:] {
			if strings.HasPrefix(line, "Pages free:") {
				words := strings.Fields(line)
				if len(words) > 0 {
					if v, err := strconv.ParseUint(words[3][:len(words)-1], 10, 64); err != nil {
						return info, fmt.Errorf("parse Pages free: %w", err)
					} else {
						pagesFree = v
					}
				}
			} else if strings.HasPrefix(line, "Pages inactive:") {
				words := strings.Fields(line)
				if len(words) > 0 {
					if v, err := strconv.ParseUint(words[3][:len(words)-1], 10, 64); err != nil {
						return info, fmt.Errorf("parse Pages inactive: %w", err)
					} else {
						pagesInactive = v
					}
				}
			} else if strings.HasPrefix(line, "Pages speculative:") {
				words := strings.Fields(line)
				if len(words) > 0 {
					if v, err := strconv.ParseUint(words[3][:len(words)-1], 10, 64); err != nil {
						return info, fmt.Errorf("parse Pages speculative: %w", err)
					} else {
						pagesSpeculative = v
					}
				}
			}
		}

		info.FreeMemory = pagesFree * pageSize
		info.AvailableMemory = (pagesFree + pagesSpeculative + pagesInactive) * pageSize
	}

	{
		out, err := exec.Command("sysctl", "vm.swapusage").Output()
		if err != nil {
			return info, fmt.Errorf("sysctl vm.swapusage: %w", err)
		}

		// Example:
		// vm.swapusage: total = 4096.00M  used = 3160.25M  free = 935.75M  (encrypted)
		txt := string(out)
		if idx := strings.Index(txt, "total ="); idx != -1 {
			words := strings.Fields(txt[idx+len("total ="):])
			swapTotalMB, err := strconv.ParseFloat(words[0][:len(words[0])-1], 64)
			if err != nil {
				return info, fmt.Errorf("parse swaptotal: %w", err)
			}
			info.SwapTotal = uint64(swapTotalMB * 1024 * 1024)
		}
		if idx := strings.Index(txt, "free ="); idx != -1 {
			words := strings.Fields(txt[idx+len("free ="):])
			swapFreeMB, err := strconv.ParseFloat(words[0][:len(words[0])-1], 64)
			if err != nil {
				return info, fmt.Errorf("parse swapfree: %w", err)
			}
			info.SwapFree = uint64(swapFreeMB * 1024 * 1024)
		}
	}

	return info, nil
}

// LinuxMemoryReader provides memory stats for Linux.
type LinuxMemoryReader struct {
}

// GetProcessList returns all active PIDs on Linux.
func (l *LinuxMemoryReader) GetProcessList() ([]int, error) {
	files, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}

	pids := make([]int, 0, len(files))
	for _, f := range files {
		if !f.IsDir() {
			continue
		}

		pid, err := strconv.Atoi(f.Name())
		if err != nil {
			continue
		}

		pids = append(pids, pid)
	}
	return pids, nil
}

// ReadProcessMemory returns VmRSS of a process in bytes on Linux.
func (l *LinuxMemoryReader) ReadProcessMemory(pid int) (uint64, error) {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")

	s := string(data)
	idx := strings.Index(s, "VmRSS:")
	if idx == -1 {
		return 0, fmt.Errorf("VmRSS not found")
	}

	line := s[idx:]
	idxN := strings.IndexByte(line, '\n')
	if idxN != -1 {
		line = line[:idxN]
	}

	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0, fmt.Errorf("VmRSS not correct")
	}

	memKB, err := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
	if err != nil {
		return 0, err
	}
	return memKB * 1024, nil
}

// ReadSystemMemory returns system memory stats parsed from /proc/meminfo.
func (l *LinuxMemoryReader) ReadSystemMemory() (SystemMemoryInfo, error) {
	info := SystemMemoryInfo{}

	data, err := os.ReadFile("/proc/meminfo")
	if err != nil {
		return info, err
	}

	s := string(data)

	lines := strings.Split(s, "\n")

	for _, line := range lines {
		if strings.HasPrefix(line, "MemTotal:") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				return info, fmt.Errorf("MemTotal has len less than 3")
			}
			memKB, err := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
			if err != nil {
				return info, err
			}
			info.TotalMemory = memKB * 1024
		} else if strings.HasPrefix(line, "MemFree:") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				return info, fmt.Errorf("MemFree has len less than 3")
			}
			memKB, err := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
			if err != nil {
				return info, err
			}
			info.FreeMemory = memKB * 1024
		} else if strings.HasPrefix(line, "MemAvailable:") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				return info, fmt.Errorf("MemAvailable has len less than 3")
			}
			memKB, err := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
			if err != nil {
				return info, err
			}
			info.AvailableMemory = memKB * 1024
		} else if strings.HasPrefix(line, "SwapTotal:") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				return info, fmt.Errorf("SwapTotal has len less than 3")
			}
			memKB, err := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
			if err != nil {
				return info, err
			}
			info.SwapTotal = memKB * 1024
		} else if strings.HasPrefix(line, "SwapFree:") {
			fields := strings.Fields(line)
			if len(fields) < 3 {
				return info, fmt.Errorf("SwapFree has len less than 3")
			}
			memKB, err := strconv.ParseUint(strings.TrimSpace(fields[1]), 10, 64)
			if err != nil {
				return info, err
			}
			info.SwapFree = memKB * 1024
		}
	}
	return info, nil
}

// FormatMemorySize renders a byte size into a readable string.
func FormatMemorySize(bytes uint64) string {
	if bytes >= 1024*1024*1024 {
		return fmt.Sprintf("%.2f GB", float64(bytes)/(1024*1024*1024))
	} else if bytes >= 1024*1024 {
		return fmt.Sprintf("%.2f MB", float64(bytes)/(1024*1024))
	} else if bytes >= 1024 {
		return fmt.Sprintf("%.2f KB", float64(bytes)/1024)
	} else {
		return fmt.Sprintf("%d B", bytes)
	}
}

// DisplayConfig defines basic display settings.
type DisplayConfig struct {
	// UpdateInterval is the refresh interval for data updates.
	UpdateInterval time.Duration

	// TopProcesses is the number of processes to display.
	TopProcesses int
}

// getShortProcessName trims process names to a compact label.
func getShortProcessName(fullName string) string {
	suffs := []string{
		"helper (renderer)",
		"helper",
		".app",
	}

	base := filepath.Base(fullName)

	for _, s := range suffs {
		if strings.HasSuffix(strings.ToLower(base), s) {
			base = base[:len(base)-len(s)]
			break
		}
	}

	words := strings.Fields(base)
	if len(words) == 0 {
		return filepath.Base(fullName)
	}

	lastWord := strings.Trim(words[len(words)-1], " -")
	if lastWord == "" {
		return filepath.Base(fullName)
	}

	if len(lastWord) > 15 {
		lastWord = lastWord[:12] + "..."
	}
	return lastWord
}

// FormatTable renders processes into a fixed-width table.
func FormatTable(processes []ProcessInfo) string {
	sb := &strings.Builder{}
	sb.WriteString(fmt.Sprintf("%-8s%-15s%10s\n", "PID", "NAME", "MEMORY"))
	sb.WriteString("--------------------------------\n")
	for _, process := range processes {
		sb.WriteString(fmt.Sprintf("%-8d%-15s%10s\n", process.PID, getShortProcessName(process.Name), FormatMemorySize(process.MemoryUsage)))
	}
	return sb.String()
}

// FormatSystemStats renders a brief summary of system memory.
func FormatSystemStats(stats SystemMemoryInfo) string {
	sb := &strings.Builder{}

	sb.WriteString("System Memory:\n")
	sb.WriteString(fmt.Sprintf("Total:%13s\n", FormatMemorySize(stats.TotalMemory)))
	sb.WriteString(fmt.Sprintf("Used:%14s (%.1f%%)\n", FormatMemorySize(stats.TotalMemory-stats.AvailableMemory), float64(stats.TotalMemory-stats.AvailableMemory)/float64(stats.TotalMemory)*100))
	sb.WriteString(fmt.Sprintf("Available:%9s\n", FormatMemorySize(stats.AvailableMemory)))
	sb.WriteString(fmt.Sprintf("Swap Used:%9s (%.1f%%)\n", FormatMemorySize(stats.SwapTotal-stats.SwapFree), float64(stats.SwapTotal-stats.SwapFree)/float64(stats.SwapTotal)*100))

	return sb.String()
}

// DisplayDashboard clears the console and prints current stats.
func DisplayDashboard(stats SystemMemoryInfo, processes []ProcessInfo, config DisplayConfig) {
	fmt.Print("\033[H\033[2J")

	fmt.Println("=== Memory Analyzer ===")
	fmt.Println()

	fmt.Print(FormatSystemStats(stats))
	fmt.Println()

	fmt.Println("Top Memory Processes:")

	procs := make([]ProcessInfo, len(processes))
	copy(procs, processes)

	sort.Slice(procs, func(i, j int) bool {
		return procs[i].MemoryUsage > procs[j].MemoryUsage
	})

	top := config.TopProcesses
	if top <= 0 || top > len(procs) {
		top = len(procs)
	}
	procs = procs[:top]

	fmt.Print(FormatTable(procs))
	fmt.Println()

	fmt.Printf("Updated: %s\n", time.Now().Format("2006-01-02 15:04:05"))
	fmt.Println("Press Ctrl+C to exit")
}

func getProcName(pid int) string {
	switch runtime.GOOS {
	case "linux":
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/comm")
		if err != nil {
			return strconv.Itoa(pid)
		}
		return strings.TrimSpace(string(b))
	case "darwin":
		out, err := exec.Command("ps", "-p", strconv.Itoa(pid), "-o", "comm=").Output()
		if err != nil {
			return strconv.Itoa(pid)
		}
		return strings.TrimSpace(string(out))
	default:
		return strconv.Itoa(pid)
	}
}

func main() {
	var reader MemoryReader
	switch runtime.GOOS {
	case "darwin":
		reader = &DarwinMemoryReader{}
	case "linux":
		reader = &LinuxMemoryReader{}
	default:
		fmt.Printf("Unsupported operating system: %s\n", runtime.GOOS)
		return
	}

	config := DisplayConfig{
		UpdateInterval: 3 * time.Second,
		TopProcesses:   10,
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	ticker := time.NewTicker(config.UpdateInterval)
	defer ticker.Stop()

	fmt.Printf("Starting Memory Analyzer on %s\n", runtime.GOOS)

	updateAndRender := func() {
		sysInfo, err := reader.ReadSystemMemory()
		if err != nil {
			fmt.Printf("Error reading system memory: %v\n", err)
			return
		}

		pids, err := reader.GetProcessList()
		if err != nil {
			fmt.Printf("Error getting process list: %v\n", err)
			return
		}

		processes := make([]ProcessInfo, 0, len(pids))
		for _, pid := range pids {
			mem, err := reader.ReadProcessMemory(pid)
			if err != nil {
				continue
			}
			processes = append(processes, ProcessInfo{
				PID:         pid,
				Name:        getProcName(pid),
				MemoryUsage: mem,
			})
		}

		DisplayDashboard(sysInfo, processes, config)
	}

	updateAndRender()

	for {
		select {
		case sig := <-sigChan:
			fmt.Printf("\nReceived signal: %v\n", sig)
			fmt.Println("Shutting down...")
			return

		case <-ticker.C:
			updateAndRender()
		}
	}
}
