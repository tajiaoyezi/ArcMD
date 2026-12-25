package vault

import (
	"os"
	"slices"
	"strings"
)

// Moved is a file or folder of a vault that went from one path to another.
type Moved struct{ From, To string }

// Moves are files and folders that moved together, none of them inside another.
type Moves []Moved

// MovesOf are the moves that take the file or folder at from to to: a
// database takes the folder of its records along, if it has one.
func MovesOf(from, to string) Moves {
	moves := Moves{{from, to}}
	if dir := RecordsDir(from); dir != "" {
		moves = append(moves, Moved{dir, RecordsDir(to)})
	}
	return moves
}

// MovesIn are the MovesOf what there is in the vault at root.
func MovesIn(root, from, to string) Moves {
	moves := MovesOf(from, to)
	return slices.DeleteFunc(moves, func(m Moved) bool {
		if m.From == from {
			return false
		}
		full, err := Resolve(root, m.From)
		if err != nil {
			return true
		}
		fi, err := os.Stat(full)
		return err != nil || !fi.IsDir()
	})
}

// Path returns the path now of what was at rel, and whether it moved.
func (m Moves) Path(rel string) (string, bool) {
	for _, p := range m {
		if rest, ok := strings.CutPrefix(rel, p.From); ok && (rest == "" || rest[0] == '/') {
			return p.To + rest, true
		}
	}
	return rel, false
}

// Back are the moves that undo m.
func (m Moves) Back() Moves {
	back := make(Moves, len(m))
	for i, p := range m {
		back[i] = Moved{p.To, p.From}
	}
	return back
}
