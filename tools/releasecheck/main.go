// Command releasecheck verifies that the Windows distribution executable can
// use the matching debug build for symbolication.
package main

import (
	"bytes"
	"debug/pe"
	"encoding/binary"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: releasecheck <distribution.exe> <debug.exe>")
		os.Exit(2)
	}
	if err := verify(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func verify(distribution, symbols string) error {
	release, err := pe.Open(distribution)
	if err != nil {
		return err
	}
	defer release.Close()
	debug, err := pe.Open(symbols)
	if err != nil {
		return err
	}
	defer debug.Close()
	releaseHeader, releaseOK := release.OptionalHeader.(*pe.OptionalHeader64)
	debugHeader, debugOK := debug.OptionalHeader.(*pe.OptionalHeader64)
	if !releaseOK || !debugOK || release.Machine != pe.IMAGE_FILE_MACHINE_AMD64 || debug.Machine != release.Machine ||
		releaseHeader.Subsystem != 2 || debugHeader.Subsystem != 2 || releaseHeader.ImageBase != debugHeader.ImageBase ||
		releaseHeader.AddressOfEntryPoint != debugHeader.AddressOfEntryPoint {
		return fmt.Errorf("expected matched Windows x64 GUI image bases and entry points")
	}

	// Check all executable sections, Go's read-only tables and Windows
	// unwind data. Identical source or entry-point addresses alone are
	// insufficient to pair a crash PC with the debug executable.
	required := map[string]bool{".text": true, ".rdata": true, ".pdata": true, ".xdata": true}
	const executable = 0x20000000
	for _, file := range []*pe.File{release, debug} {
		for _, s := range file.Sections {
			if s.Characteristics&executable != 0 {
				required[s.Name] = true
			}
		}
	}
	for name := range required {
		a, b := release.Section(name), debug.Section(name)
		if a == nil || b == nil || a.VirtualAddress != b.VirtualAddress || a.VirtualSize != b.VirtualSize ||
			a.Characteristics != b.Characteristics {
			return fmt.Errorf("section %s does not have a matching layout", name)
		}
		left, leftErr := a.Data()
		right, rightErr := b.Data()
		if leftErr != nil || rightErr != nil || !bytes.Equal(left, right) {
			return fmt.Errorf("section %s does not have matching bytes", name)
		}
	}
	icons, err := resourceBytes(release.Section(".rsrc"))
	if err != nil {
		return err
	}
	other, err := resourceBytes(debug.Section(".rsrc"))
	if err != nil {
		return err
	}
	if !bytes.Equal(icons, other) {
		return fmt.Errorf("Windows resources differ")
	}

	// Deployed crash addresses are converted from module RVAs to the
	// preferred image base of the binary read by addr2line.
	entryPC := releaseHeader.ImageBase + uint64(releaseHeader.AddressOfEntryPoint)
	entry, err := symbolAt(symbols, entryPC, "_rt0_amd64_windows")
	if err != nil {
		return err
	}
	fmt.Printf("Matched distribution entry RVA %#x → %s\n", releaseHeader.AddressOfEntryPoint, entry)
	for _, sym := range debug.Symbols {
		if sym.Name != "main.main" || sym.SectionNumber <= 0 || int(sym.SectionNumber) > len(debug.Sections) {
			continue
		}
		s := debug.Sections[sym.SectionNumber-1]
		if s.Name != ".text" || sym.Value >= s.VirtualSize {
			break
		}
		addr := releaseHeader.ImageBase + uint64(s.VirtualAddress) + uint64(sym.Value)
		line, err := symbolAt(symbols, addr, "main.main")
		if err != nil {
			return err
		}
		fmt.Printf("Matched application RVA %#x → %s\n", addr-releaseHeader.ImageBase, line)
		return nil
	}
	return fmt.Errorf("debug artifact has no main.main symbol in the matched distribution code")
}

func symbolAt(symbols string, pc uint64, name string) (string, error) {
	cmd := exec.Command("go", "tool", "addr2line", symbols)
	cmd.Stdin = strings.NewReader(fmt.Sprintf("%x\n", pc))
	output, err := cmd.CombinedOutput()
	rows := strings.Split(strings.TrimSpace(string(output)), "\n")
	if err != nil || len(rows) != 2 || strings.TrimSpace(rows[0]) != name ||
		strings.TrimSpace(rows[1]) == "?:0" || !strings.Contains(rows[1], ":") {
		return "", fmt.Errorf("cannot symbolicate %#x as %s: %s", pc, name, output)
	}
	return name + " " + strings.TrimSpace(rows[1]), nil
}

// Resource directories use section-relative offsets, except for the data
// addresses in their leaves. Normalize those RVAs to compare the payloads
// and tree (icons, application manifest, etc.) after moving the section.
func resourceBytes(section *pe.Section) ([]byte, error) {
	if section == nil {
		return nil, fmt.Errorf("Windows resources are missing")
	}
	data, err := section.Data()
	if err != nil || uint64(section.VirtualSize) > uint64(len(data)) {
		return nil, fmt.Errorf("cannot read Windows resources")
	}
	data = data[:section.VirtualSize]
	leaves := make(map[uint32]bool)
	directories := make(map[uint64]bool)
	end := uint64(len(data))
	var walk func(uint64, int) bool
	walk = func(off uint64, depth int) bool {
		if depth > 3 || off+16 > end || directories[off] {
			return false
		}
		directories[off] = true
		count := uint64(binary.LittleEndian.Uint16(data[off+12:])) + uint64(binary.LittleEndian.Uint16(data[off+14:]))
		for i := range count {
			at := off + 16 + 8*i
			if at+8 > end {
				return false
			}
			ptr := binary.LittleEndian.Uint32(data[at+4:])
			if ptr&0x80000000 != 0 {
				if !walk(uint64(ptr&0x7fffffff), depth+1) {
					return false
				}
				continue
			}
			if leaves[ptr] {
				continue
			}
			leaf := uint64(ptr)
			if leaf+16 > end {
				return false
			}
			rva, size := binary.LittleEndian.Uint32(data[leaf:]), binary.LittleEndian.Uint32(data[leaf+4:])
			if rva < section.VirtualAddress || uint64(rva-section.VirtualAddress)+uint64(size) > end {
				return false
			}
			binary.LittleEndian.PutUint32(data[leaf:], rva-section.VirtualAddress)
			leaves[ptr] = true
		}
		return true
	}
	if !walk(0, 0) || len(leaves) == 0 {
		return nil, fmt.Errorf("invalid Windows resource directory")
	}
	return data, nil
}
