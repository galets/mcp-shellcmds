package shellcmds

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

const embeddedSpecDelimiter = "# ---"

func readEmbeddedSpec(path string) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	return extractEmbeddedSpec(f)
}

// extractEmbeddedSpec extracts an Embedded Spec YAML block bounded by `# ---`
// comment delimiters appearing immediately after an optional `#!` shebang line
// and optional blank lines. Each line inside the block has its leading `#` and
// at most one following space stripped.
func extractEmbeddedSpec(r io.Reader) ([]byte, bool, error) {
	br := bufio.NewReader(r)

	// Bail out early on binary files or Commands that do not start with a
	// comment, shebang, or whitespace, avoiding an unbounded ReadString('\n').
	peek, err := br.Peek(1)
	if err != nil {
		if errors.Is(err, io.EOF) {
			return nil, false, nil
		}
		return nil, false, err
	}
	switch peek[0] {
	case '#', ' ', '\t', '\r', '\n':
	default:
		return nil, false, nil
	}

	readLine := func() (string, bool, error) {
		line, err := br.ReadString('\n')
		if err != nil && !errors.Is(err, io.EOF) {
			return "", false, err
		}
		if errors.Is(err, io.EOF) && line == "" {
			return "", true, nil
		}
		line = strings.TrimSuffix(line, "\n")
		line = strings.TrimSuffix(line, "\r")
		return line, false, nil
	}

	line, eof, err := readLine()
	if err != nil || eof {
		return nil, false, err
	}

	// Skip optional shebang line.
	if strings.HasPrefix(line, "#!") {
		line, eof, err = readLine()
		if err != nil || eof {
			return nil, false, err
		}
	}

	// Skip optional blank lines before the opening delimiter.
	for strings.TrimSpace(line) == "" {
		line, eof, err = readLine()
		if err != nil || eof {
			return nil, false, err
		}
	}

	if strings.TrimRight(line, " \t") != embeddedSpecDelimiter {
		return nil, false, nil
	}

	var yamlLines []string
	for {
		line, eof, err = readLine()
		if err != nil {
			return nil, true, err
		}
		if eof {
			return nil, true, fmt.Errorf("unclosed embedded spec delimiter %q", embeddedSpecDelimiter)
		}
		if strings.TrimRight(line, " \t") == embeddedSpecDelimiter {
			return []byte(strings.Join(yamlLines, "\n")), true, nil
		}
		if after, ok := strings.CutPrefix(line, "#"); ok {
			line = strings.TrimPrefix(after, " ")
		}
		yamlLines = append(yamlLines, line)
	}
}
