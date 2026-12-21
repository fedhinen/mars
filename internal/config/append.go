package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"reflect"
	"strings"

	"gopkg.in/yaml.v3"
)

// AppendBookmark adds a bookmark to the config file at path without
// rewriting the rest of it, so the user's comments and blank lines survive.
// It creates the file (0600) when it does not exist and rejects a bookmark
// whose name is already taken.
//
// When bookmarks is a block sequence, or missing, the new entry is inserted
// as text; any other shape (bookmarks: [] or an empty key) falls back to
// editing the yaml.Node tree, which keeps comments but not blank lines.
func AppendBookmark(path string, bookmark Bookmark) error {
	if err := validateBookmark(bookmark); err != nil {
		return err
	}
	if len(bookmark.Tunnels) == 0 {
		bookmark.Tunnels = nil
	}
	contents, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("reading config %q: %w", path, err)
	}
	var existing Config
	if err := yaml.Unmarshal(contents, &existing); err != nil {
		return fmt.Errorf("parsing config %q: %w", path, err)
	}
	for _, current := range existing.Bookmarks {
		if current.Name == bookmark.Name {
			return fmt.Errorf("bookmark %q already exists", bookmark.Name)
		}
	}

	var document yaml.Node
	if err := yaml.Unmarshal(contents, &document); err != nil {
		return fmt.Errorf("parsing config %q: %w", path, err)
	}
	updated, err := appendBookmarkText(contents, &document, bookmark)
	if err == nil && !appendedOnly(updated, existing, bookmark) {
		err = errors.New("text insertion produced an unexpected config")
	}
	if err != nil {
		if updated, err = appendBookmarkNode(&document, bookmark); err != nil {
			return err
		}
		if !appendedOnly(updated, existing, bookmark) {
			return fmt.Errorf("could not add bookmark %q to config %q", bookmark.Name, path)
		}
	}
	return writeFileAtomic(path, updated)
}

// appendBookmarkText inserts the bookmark as YAML text after the last line of
// the bookmarks block sequence, or adds a bookmarks key at the end.
func appendBookmarkText(contents []byte, document *yaml.Node, bookmark Bookmark) ([]byte, error) {
	root, err := rootMapping(document)
	if err != nil {
		return nil, err
	}
	text := string(contents)
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	if text == "" {
		lines = nil
	}

	keyIndex := mappingKey(root, "bookmarks")
	if keyIndex < 0 {
		item, err := renderItem(bookmark, 2)
		if err != nil {
			return nil, err
		}
		prefix := strings.TrimRight(text, "\n")
		if prefix != "" {
			prefix += "\n\n"
		}
		return []byte(prefix + "bookmarks:\n" + item), nil
	}

	sequence := root.Content[keyIndex+1]
	if sequence.Kind != yaml.SequenceNode || sequence.Style&yaml.FlowStyle != 0 || len(sequence.Content) == 0 {
		return nil, errors.New("bookmarks is not a block sequence")
	}
	first := sequence.Content[0]
	firstLine := lines[first.Line-1]
	dash := len(firstLine) - len(strings.TrimLeft(firstLine, " "))
	if !strings.HasPrefix(firstLine[dash:], "-") {
		return nil, errors.New("cannot locate the bookmarks sequence")
	}

	// The sequence ends before the next top-level key, or at the end of the
	// file; blank lines and column-0 comments in between belong to what
	// follows.
	end := len(lines)
	if keyIndex+2 < len(root.Content) {
		end = root.Content[keyIndex+2].Line - 1
	}
	for end > 0 {
		line := lines[end-1]
		if strings.TrimSpace(line) != "" && !strings.HasPrefix(line, "#") {
			break
		}
		end--
	}

	item, err := renderItem(bookmark, dash)
	if err != nil {
		return nil, err
	}
	insert := strings.Split(strings.TrimSuffix(item, "\n"), "\n")
	last := sequence.Content[len(sequence.Content)-1]
	// Keep the user's style of separating items with a blank line, looking
	// past the comments right above the last item.
	previous := last.Line - 2
	for previous >= 0 && strings.HasPrefix(strings.TrimSpace(lines[previous]), "#") {
		previous--
	}
	if len(sequence.Content) > 1 && previous >= 0 && strings.TrimSpace(lines[previous]) == "" {
		insert = append([]string{""}, insert...)
	}
	result := append([]string{}, lines[:end]...)
	result = append(result, insert...)
	result = append(result, lines[end:]...)
	return []byte(strings.Join(result, "\n") + "\n"), nil
}

// appendBookmarkNode adds the bookmark to the yaml.Node tree and re-encodes
// it. Comments survive; blank lines do not.
func appendBookmarkNode(document *yaml.Node, bookmark Bookmark) ([]byte, error) {
	if document.Kind == 0 {
		document.Kind = yaml.DocumentNode
	}
	if len(document.Content) == 0 {
		document.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	root, err := rootMapping(document)
	if err != nil {
		return nil, err
	}
	var item yaml.Node
	if err := item.Encode(bookmark); err != nil {
		return nil, fmt.Errorf("encoding bookmark: %w", err)
	}
	keyIndex := mappingKey(root, "bookmarks")
	if keyIndex < 0 {
		root.Content = append(root.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "bookmarks"},
			&yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"},
		)
		keyIndex = len(root.Content) - 2
	}
	sequence := root.Content[keyIndex+1]
	switch {
	case sequence.Kind == yaml.SequenceNode:
	case sequence.Kind == yaml.ScalarNode && sequence.Tag == "!!null":
		*sequence = yaml.Node{
			Kind: yaml.SequenceNode, Tag: "!!seq",
			HeadComment: sequence.HeadComment, LineComment: sequence.LineComment, FootComment: sequence.FootComment,
		}
	default:
		return nil, errors.New("config key bookmarks is not a list")
	}
	if len(sequence.Content) == 0 {
		sequence.Style &^= yaml.FlowStyle
	}
	sequence.Content = append(sequence.Content, &item)

	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(document); err != nil {
		return nil, fmt.Errorf("encoding config: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return nil, fmt.Errorf("encoding config: %w", err)
	}
	return buffer.Bytes(), nil
}

// appendedOnly reports whether updated parses to the previous config plus
// exactly one new bookmark at the end.
func appendedOnly(updated []byte, previous Config, bookmark Bookmark) bool {
	var parsed Config
	if err := yaml.Unmarshal(updated, &parsed); err != nil {
		return false
	}
	if len(parsed.Bookmarks) != len(previous.Bookmarks)+1 {
		return false
	}
	if !reflect.DeepEqual(parsed.Bookmarks[len(parsed.Bookmarks)-1], bookmark) {
		return false
	}
	parsed.Bookmarks = parsed.Bookmarks[:len(parsed.Bookmarks)-1]
	if len(parsed.Bookmarks) == 0 && len(previous.Bookmarks) == 0 {
		parsed.Bookmarks, previous.Bookmarks = nil, nil
	}
	return reflect.DeepEqual(parsed, previous)
}

func rootMapping(document *yaml.Node) (*yaml.Node, error) {
	if document.Kind == 0 || len(document.Content) == 0 {
		return &yaml.Node{Kind: yaml.MappingNode}, nil
	}
	root := document.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("config is not a YAML mapping")
	}
	return root, nil
}

func mappingKey(mapping *yaml.Node, key string) int {
	for index := 0; index+1 < len(mapping.Content); index += 2 {
		if mapping.Content[index].Value == key {
			return index
		}
	}
	return -1
}

// renderItem renders the bookmark as a block sequence item whose dash sits
// at column indent.
func renderItem(bookmark Bookmark, indent int) (string, error) {
	var buffer bytes.Buffer
	encoder := yaml.NewEncoder(&buffer)
	encoder.SetIndent(2)
	if err := encoder.Encode(bookmark); err != nil {
		return "", fmt.Errorf("encoding bookmark: %w", err)
	}
	if err := encoder.Close(); err != nil {
		return "", fmt.Errorf("encoding bookmark: %w", err)
	}
	lines := strings.Split(strings.TrimSuffix(buffer.String(), "\n"), "\n")
	pad := strings.Repeat(" ", indent)
	for index, line := range lines {
		if index == 0 {
			lines[index] = pad + "- " + line
		} else {
			lines[index] = pad + "  " + line
		}
	}
	return strings.Join(lines, "\n") + "\n", nil
}
