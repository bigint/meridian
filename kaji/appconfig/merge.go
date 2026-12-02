package appconfig

import "go.yaml.in/yaml/v3"

// tree is a parsed config file, or the merge of two, remembering which file
// each node came from so errors can name it.
type tree struct {
	root *yaml.Node
	file map[*yaml.Node]string
	path string // the file used when a node has no recorded origin
}

func (t *tree) mark(n *yaml.Node, file string) {
	t.file[n] = file
	for _, c := range n.Content {
		t.mark(c, file)
	}
}

func (t *tree) fileOf(n *yaml.Node) string {
	if f, ok := t.file[n]; ok {
		return f
	}
	return t.path
}

// merge lays over on base: mappings merge key by key, recursively, and
// anything else in over replaces what base has. Keys keep base's order, and
// keys only over has come after.
func merge(base, over *tree) *tree {
	t := &tree{file: base.file, path: base.path}
	for n, f := range over.file {
		t.file[n] = f
	}
	t.root = mergeNodes(t, base.root, over.root)
	return t
}

func mergeNodes(t *tree, base, over *yaml.Node) *yaml.Node {
	if base.Kind != yaml.MappingNode || over.Kind != yaml.MappingNode {
		return over
	}
	m := &yaml.Node{Kind: yaml.MappingNode, Tag: base.Tag, Line: base.Line, Column: base.Column}
	t.file[m] = t.fileOf(base)
	used := make([]bool, len(over.Content)/2)
	for i := 0; i+1 < len(base.Content); i += 2 {
		k, v := base.Content[i], base.Content[i+1]
		j := find(over, k.Value)
		if j < 0 {
			m.Content = append(m.Content, k, v)
			continue
		}
		used[j/2] = true
		m.Content = append(m.Content, over.Content[j], mergeNodes(t, v, over.Content[j+1]))
	}
	for i := 0; i+1 < len(over.Content); i += 2 {
		if !used[i/2] {
			m.Content = append(m.Content, over.Content[i], over.Content[i+1])
		}
	}
	return m
}

// find is the index of key in mapping n, or -1.
func find(n *yaml.Node, key string) int {
	for i := 0; i+1 < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			return i
		}
	}
	return -1
}
