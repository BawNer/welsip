package sfc

// Block represents a single top-level section inside a .gwan Single-File Component.
type Block struct {
	Type        string
	Attrs       map[string]string
	Content     string
	TagLine     int // 1-based line number of the opening <tag>
	StartLine   int // 1-based line number where Content begins
	SelfClosing bool
}

// Document represents a parsed .gwan file.
type Document struct {
	FilePath string
	Blocks   []Block
}

// BlocksByType returns all blocks matching the given tag name.
func (d *Document) BlocksByType(typ string) []Block {
	var out []Block
	for _, b := range d.Blocks {
		if b.Type == typ {
			out = append(out, b)
		}
	}
	return out
}

// FirstBlock returns the first block matching the given tag name, if any.
func (d *Document) FirstBlock(typ string) (Block, bool) {
	for _, b := range d.Blocks {
		if b.Type == typ {
			return b, true
		}
	}
	return Block{}, false
}
