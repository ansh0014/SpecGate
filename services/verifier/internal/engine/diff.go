package engine

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

type AddedLine struct {
	File string
	Line int
	Text string
}

type SourceLine struct {
	File  string
	Line  int
	Text  string
	Added bool
}

type ParsedDiff struct {
	Files        []string
	DeletedFiles []string
	AddedLines   []AddedLine
	NewLines     []SourceLine
}

func pathToken(s string) (string, string, error) {
	s = strings.TrimLeft(s, " \t")
	if s == "" {
		return "", "", fmt.Errorf("missing path")
	}
	if s[0] == '"' {
		for i := 1; i < len(s); i++ {
			if s[i] == '"' && s[i-1] != '\\' {
				p, err := strconv.Unquote(s[:i+1])
				return p, s[i+1:], err
			}
		}
		return "", "", fmt.Errorf("unterminated quoted path")
	}
	end := strings.IndexAny(s, " \t")
	if end < 0 {
		return s, "", nil
	}
	return s[:end], s[end:], nil
}

func stripPrefix(p, prefix string) string { return strings.TrimPrefix(p, prefix) }

func ParseUnifiedDiff(raw string) (ParsedDiff, error) {
	out := ParsedDiff{Files: []string{}, DeletedFiles: []string{}, AddedLines: []AddedLine{}}
	seen := map[string]bool{}
	addFile := func(p string) {
		if p != "" && p != "/dev/null" && !seen[p] {
			out.Files = append(out.Files, p)
			seen[p] = true
		}
	}
	var oldPath, newPath, file string
	oldLine, newLine, oldRemaining, newRemaining := 0, 0, 0, 0
	inHunk := false
	lines := strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n")
	for index, line := range lines {
		if inHunk {
			if oldRemaining == 0 && newRemaining == 0 {
				inHunk = false
			} else {
				switch {
				case strings.HasPrefix(line, `\ No newline at end of file`):
					continue
				case strings.HasPrefix(line, "+"):
					if newRemaining == 0 {
						return out, fmt.Errorf("hunk has too many added lines")
					}
					out.AddedLines = append(out.AddedLines, AddedLine{File: file, Line: newLine, Text: line[1:]})
					out.NewLines = append(out.NewLines, SourceLine{File: file, Line: newLine, Text: line[1:], Added: true})
					newLine++
					newRemaining--
					continue
				case strings.HasPrefix(line, "-"):
					if oldRemaining == 0 {
						return out, fmt.Errorf("hunk has too many removed lines")
					}
					oldLine++
					oldRemaining--
					continue
				case strings.HasPrefix(line, " "):
					if oldRemaining == 0 || newRemaining == 0 {
						return out, fmt.Errorf("hunk context exceeds declared lines")
					}
					oldLine++
					newLine++
					out.NewLines = append(out.NewLines, SourceLine{File: file, Line: newLine - 1, Text: line[1:]})
					oldRemaining--
					newRemaining--
					continue
				default:
					return out, fmt.Errorf("incomplete hunk at line %d", index+1)
				}
			}
		}
		switch {
		case strings.HasPrefix(line, "diff --git "):
			first, rest, err := pathToken(strings.TrimPrefix(line, "diff --git "))
			if err != nil {
				return out, err
			}
			second, _, err := pathToken(rest)
			if err != nil {
				return out, err
			}
			oldPath, newPath = stripPrefix(first, "a/"), stripPrefix(second, "b/")
			file = newPath
			addFile(file)
		case strings.HasPrefix(line, "--- "):
			p, _, err := pathToken(strings.TrimPrefix(line, "--- "))
			if err != nil {
				return out, err
			}
			oldPath = stripPrefix(p, "a/")
		case strings.HasPrefix(line, "+++ "):
			p, _, err := pathToken(strings.TrimPrefix(line, "+++ "))
			if err != nil {
				return out, err
			}
			newPath = stripPrefix(p, "b/")
			if newPath == "/dev/null" {
				file = oldPath
				out.DeletedFiles = append(out.DeletedFiles, file)
			} else {
				file = newPath
			}
			addFile(file)
		case strings.HasPrefix(line, "@@ "):
			m := hunkHeader.FindStringSubmatch(line)
			if m == nil || file == "" {
				return out, fmt.Errorf("invalid hunk header at line %d", index+1)
			}
			oldLine, _ = strconv.Atoi(m[1])
			newLine, _ = strconv.Atoi(m[3])
			oldRemaining, newRemaining = 1, 1
			if m[2] != "" {
				oldRemaining, _ = strconv.Atoi(m[2])
			}
			if m[4] != "" {
				newRemaining, _ = strconv.Atoi(m[4])
			}
			inHunk = true
		}
	}
	if inHunk && (oldRemaining != 0 || newRemaining != 0) {
		return out, fmt.Errorf("incomplete final hunk")
	}
	return out, nil
}
