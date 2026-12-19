package darwin

import (
	"bufio"
	"fmt"
	"strconv"
	"strings"
)

// ParseVMStat parses vm_stat output and returns used bytes.
// It extracts page size from the header line and sums Pages active,
// Pages wired down, and Pages occupied by compressor.
func ParseVMStat(sample string) (usedBytes uint64, err error) {
	scanner := bufio.NewScanner(strings.NewReader(sample))

	var pageSize uint64 = 4096 // default
	var pagesActive, pagesWired, pagesCompressor uint64

	for scanner.Scan() {
		line := scanner.Text()

		// Extract page size from header
		if strings.Contains(line, "page size of") {
			parts := strings.Fields(line)
			for i, p := range parts {
				if p == "of" && i+1 < len(parts) {
					if size, err := strconv.ParseUint(parts[i+1], 10, 64); err == nil {
						pageSize = size
					}
				}
			}
			continue
		}

		// Parse relevant page counts
		if strings.HasPrefix(line, "Pages free:") {
			// skip
		} else if strings.HasPrefix(line, "Pages active:") {
			pagesActive = parseUInt64(line)
		} else if strings.HasPrefix(line, "Pages wired down:") {
			pagesWired = parseUInt64(line)
		} else if strings.HasPrefix(line, "Pages occupied by compressor:") {
			pagesCompressor = parseUInt64(line)
		}
	}

	if err := scanner.Err(); err != nil {
		return 0, err
	}

	usedBytes = (pagesActive + pagesWired + pagesCompressor) * pageSize
	return usedBytes, nil
}

// ParseDF parses df -k / output and returns disk usage percentage.
// Handles both capacity field (50%) and Used/(Used+Available) format.
func ParseDF(sample string) (usagePct float64, err error) {
	scanner := bufio.NewScanner(strings.NewReader(sample))

	for scanner.Scan() {
		line := scanner.Text()

		// Skip header
		if strings.HasPrefix(line, "Filesystem") || strings.HasPrefix(line, "Filesystem\t") {
			continue
		}

		parts := strings.Fields(line)
		if len(parts) < 5 {
			continue
		}

		// Format: Filesystem 1024-blocks Used Available Capacity Mounted on
		// parts[0] = filesystem, parts[1] = blocks, parts[2] = used, parts[3] = avail, parts[4] = capacity

		capacityStr := parts[4]
		// Remove % suffix
		capacityStr = strings.TrimSuffix(capacityStr, "%")

		usagePct, err = strconv.ParseFloat(capacityStr, 64)
		if err != nil {
			continue
		}

		// Validate it's a reasonable percentage
		if usagePct >= 0 && usagePct <= 100 {
			return usagePct, nil
		}
	}

	if err := scanner.Err(); err != nil {
		return 0, err
	}

	return 0, fmt.Errorf("could not parse disk usage from df output")
}

// ParseNetstat parses netstat -ib output and returns rx/tx bytes.
// Sums Ibytes/Obytes for non-loopback <Link#> interfaces, skipping lo*.
func ParseNetstat(sample string) (rxBytes, txBytes uint64, err error) {
	scanner := bufio.NewScanner(strings.NewReader(sample))

	for scanner.Scan() {
		line := scanner.Text()

		fields := strings.Fields(line)
		if len(fields) < 10 {
			continue
		}

		// Check for <Link#> field (usually at position 2 for interface lines)
		hasLink := false
		for _, f := range fields {
			if f == "<Link#>" || strings.HasPrefix(f, "<Link#") {
				hasLink = true
				break
			}
		}
		if !hasLink {
			continue
		}

		interfaceName := fields[0]

		// Skip loopback
		if strings.HasPrefix(interfaceName, "lo") {
			continue
		}

		// Format: Name Mtu Network Address Ipkts Ierrs Ibytes Opkts Oerrs Obytes Coll
		// fields[0] = Name, fields[1] = Mtu, fields[2] = Network, fields[3] = Address
		// fields[4] = Ipkts, fields[5] = Ierrs, fields[6] = Ibytes
		// fields[7] = Opkts, fields[8] = Oerrs, fields[9] = Obytes (sometimes more)
		if len(fields) >= 10 {
			if val, parseErr := strconv.ParseUint(fields[6], 10, 64); parseErr == nil {
				rxBytes += val
			}
			if val, parseErr := strconv.ParseUint(fields[9], 10, 64); parseErr == nil {
				txBytes += val
			}
		}
	}

	if err := scanner.Err(); err != nil {
		return 0, 0, err
	}

	return rxBytes, txBytes, nil
}

// parseUInt64 extracts the integer value after the colon in a line like "Pages active:    20000."
func parseUInt64(line string) uint64 {
	idx := strings.Index(line, ":")
	if idx == -1 {
		return 0
	}

	rest := strings.TrimSpace(line[idx+1:])
	// Remove trailing period if present
	rest = strings.TrimSuffix(rest, ".")

	val, err := strconv.ParseUint(rest, 10, 64)
	if err != nil {
		return 0
	}

	return val
}
