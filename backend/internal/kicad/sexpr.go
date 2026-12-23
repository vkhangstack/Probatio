// Package kicad parses KiCad .kicad_pcb files (s-expression format, v5..v10).
package kicad

import (
	"fmt"
	"strconv"
	"strings"
)

// Node is one s-expression: either an atom (IsList=false) or a list.
type Node struct {
	Atom   string
	IsList bool
	Kids   []*Node
}

// Head returns the first atom of a list ("segment", "pad", ...).
func (n *Node) Head() string {
	if n == nil || !n.IsList || len(n.Kids) == 0 || n.Kids[0].IsList {
		return ""
	}
	return n.Kids[0].Atom
}

// Child returns the first child list whose head is name.
func (n *Node) Child(name string) *Node {
	if n == nil {
		return nil
	}
	for _, k := range n.Kids {
		if k.IsList && k.Head() == name {
			return k
		}
	}
	return nil
}

// Children returns all child lists whose head is name.
func (n *Node) Children(name string) []*Node {
	var out []*Node
	if n == nil {
		return out
	}
	for _, k := range n.Kids {
		if k.IsList && k.Head() == name {
			out = append(out, k)
		}
	}
	return out
}

// Str returns the atom at position i (0 is the head), or "".
func (n *Node) Str(i int) string {
	if n == nil || i >= len(n.Kids) || n.Kids[i].IsList {
		return ""
	}
	return n.Kids[i].Atom
}

// Float returns the atom at position i parsed as float, or 0.
func (n *Node) Float(i int) float64 {
	f, _ := strconv.ParseFloat(n.Str(i), 64)
	return f
}

// Atoms returns all atom kids after the head.
func (n *Node) Atoms() []string {
	var out []string
	if n == nil {
		return out
	}
	for i, k := range n.Kids {
		if i == 0 || k.IsList {
			continue
		}
		out = append(out, k.Atom)
	}
	return out
}

// HasAtom reports whether any atom kid (after head) equals s.
func (n *Node) HasAtom(s string) bool {
	for _, a := range n.Atoms() {
		if a == s {
			return true
		}
	}
	return false
}

// Parse parses a full s-expression document and returns the root list.
func Parse(src string) (*Node, error) {
	p := &parser{s: src}
	p.skipSpace()
	if p.i >= len(p.s) || p.s[p.i] != '(' {
		return nil, fmt.Errorf("not an s-expression document")
	}
	return p.list()
}

type parser struct {
	s string
	i int
}

func (p *parser) skipSpace() {
	for p.i < len(p.s) {
		c := p.s[p.i]
		if c == ' ' || c == '\t' || c == '\n' || c == '\r' {
			p.i++
			continue
		}
		return
	}
}

func (p *parser) list() (*Node, error) {
	// assumes p.s[p.i] == '('
	p.i++
	n := &Node{IsList: true}
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			return nil, fmt.Errorf("unexpected end of input")
		}
		switch p.s[p.i] {
		case ')':
			p.i++
			return n, nil
		case '(':
			k, err := p.list()
			if err != nil {
				return nil, err
			}
			n.Kids = append(n.Kids, k)
		case '"':
			a, err := p.quoted()
			if err != nil {
				return nil, err
			}
			n.Kids = append(n.Kids, &Node{Atom: a})
		default:
			start := p.i
			for p.i < len(p.s) {
				c := p.s[p.i]
				if c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '(' || c == ')' {
					break
				}
				p.i++
			}
			n.Kids = append(n.Kids, &Node{Atom: p.s[start:p.i]})
		}
	}
}

func (p *parser) quoted() (string, error) {
	p.i++ // opening quote
	var b strings.Builder
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch c {
		case '\\':
			if p.i+1 < len(p.s) {
				next := p.s[p.i+1]
				switch next {
				case 'n':
					b.WriteByte('\n')
				case 't':
					b.WriteByte('\t')
				default:
					b.WriteByte(next)
				}
				p.i += 2
				continue
			}
			p.i++
		case '"':
			p.i++
			return b.String(), nil
		default:
			b.WriteByte(c)
			p.i++
		}
	}
	return "", fmt.Errorf("unterminated string")
}
