package components

import "strings"

// FileClass holds boolean classification flags for a package file name.
// IsGno is true for test files too (they end in ".gno").
type FileClass struct {
	IsGno     bool
	IsTest    bool
	IsReadme  bool
	IsLicense bool
	IsToml    bool
}

// ClassifyFile categorizes a file name once so callers don't re-implement the
// suffix checks. ReLicenseFileName is the shared license-name matcher.
func ClassifyFile(name string) FileClass {
	return FileClass{
		IsGno:     strings.HasSuffix(name, ".gno"),
		IsTest:    strings.HasSuffix(name, "_test.gno") || strings.HasSuffix(name, "_filetest.gno"),
		IsReadme:  name == "README.md",
		IsLicense: ReLicenseFileName.MatchString(name),
		IsToml:    strings.HasSuffix(name, ".toml"),
	}
}

// maxListedFiles caps the file links one package page writes. A package may
// hold any number of files, so the list is cut before links are built.
const maxListedFiles = maxOverviewSymbols

// listedFiles returns files unchanged up to maxListedFiles. Past it, it walks
// files once and keeps up to maxListedFiles names, lower ranks first, each
// rank in listing order. A rank of -1 drops the name. It reports whether a
// ranked name was left out.
func listedFiles(files []string, rank func(string) int) ([]string, bool) {
	if len(files) <= maxListedFiles {
		return files, false
	}
	var groups [4][]string
	ranked := 0
	for _, name := range files {
		if r := rank(name); r >= 0 {
			ranked++
			if len(groups[r]) < maxListedFiles {
				groups[r] = append(groups[r], name)
			}
		}
	}
	listed := make([]string, 0, maxListedFiles)
	for _, g := range groups {
		listed = append(listed, g[:min(len(g), maxListedFiles-len(listed))]...)
	}
	return listed, ranked > maxListedFiles
}

// codeFirst ranks .gno files before tests, and tests before the rest.
func codeFirst(name string) int {
	switch c := ClassifyFile(name); {
	case c.IsTest:
		return 1
	case c.IsGno:
		return 0
	}
	return 2
}
