package host

import (
	"fmt"
	"slices"
	"strings"
)

// A tokenizer follows the IR's statics as HTML far enough to know where
// each dynamic renders: in text, between a start tag's attributes, or in a
// quoted attribute value (whose tag and attribute decide how a value is
// sanitized, as a Go component's attribute expression is). It is no full
// HTML parser: it checks what the compiler's markup must be — elements
// closed in order, nothing dynamic inside a comment, a <script> or a
// <style>, or an unquoted attribute value.

const (
	stText          uint8 = iota
	stTagOpen             // after <
	stTagName             // in a start tag's name
	stEndTag              // in an end tag's name
	stEndTagRest          // after an end tag's name, before >
	stInTag               // between a start tag's attributes
	stAttrName            // in an attribute's name
	stAfterAttrName       // after it, before = or the next attribute
	stBeforeValue         // after =
	stAttrValue           // in a quoted attribute value
	stUnquoted            // in an unquoted attribute value
	stSelfClose           // after / in a start tag
	stBang                // in <!…>
	stComment             // in <!-- … -->
	stRaw                 // in a <script>'s or <style>'s content
)

// htmlCtx is where a dynamic renders: text, a start tag's attributes
// (stInTag), or a quoted attribute value (stAttrValue) of attr on tag.
type htmlCtx struct {
	kind uint8
	tag  string
	attr string
}

type tokenizer struct {
	st    uint8
	tag   string   // the start tag being read, or the raw text element's
	attr  string   // the attribute being read
	quote byte     // its value's quote
	name  []byte   // a name being read
	depth int      // the elements open since the tree began
	stack []string // their tags
	bang  int      // <!: the dashes after it so far; in a comment, the dashes seen
	raw   int      // in a raw text element, how much of its end tag matched
}

var voids = []string{"area", "base", "br", "col", "embed", "hr", "img", "input", "link", "meta", "param", "source", "track", "wbr"}

func isNameByte(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' || '0' <= c && c <= '9' || c == '-' || c == '_' || c == ':' || c == '.'
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func (tk *tokenizer) where() string {
	switch tk.st {
	case stText:
		if tk.depth > 0 {
			return "<" + tk.stack[len(tk.stack)-1] + ">"
		}
		return "text"
	case stInTag, stAfterAttrName, stTagName, stAttrName, stSelfClose:
		return "the start tag <" + tk.tag + ">"
	case stAttrValue, stBeforeValue, stUnquoted:
		return "the value of " + tk.attr + " on <" + tk.tag + ">"
	case stComment, stBang:
		return "a comment"
	case stRaw:
		return "the content of <" + tk.tag + ">"
	case stEndTag, stEndTagRest:
		return "an end tag"
	}
	return "a tag"
}

// at is where a dynamic at the tokenizer's position renders; an error
// when it can't render there.
func (tk *tokenizer) at() (htmlCtx, error) {
	switch tk.st {
	case stTagName:
		tk.tag, tk.st = strings.ToLower(string(tk.name)), stInTag
	case stAttrName:
		tk.attr, tk.st = strings.ToLower(string(tk.name)), stAfterAttrName
	}
	switch tk.st {
	case stText:
		return htmlCtx{kind: stText}, nil
	case stInTag, stAfterAttrName:
		tk.st = stInTag
		return htmlCtx{kind: stInTag, tag: tk.tag}, nil
	case stAttrValue:
		return htmlCtx{kind: stAttrValue, tag: tk.tag, attr: tk.attr}, nil
	case stUnquoted, stBeforeValue:
		return htmlCtx{}, fmt.Errorf("a dynamic in the unquoted value of %s on <%s>: quote it", tk.attr, tk.tag)
	}
	return htmlCtx{}, fmt.Errorf("nothing dynamic renders inside %s", tk.where())
}

func (tk *tokenizer) feed(s string) error {
	for i := 0; i < len(s); i++ {
		if err := tk.step(s[i]); err != nil {
			return err
		}
	}
	return nil
}

func (tk *tokenizer) step(c byte) error {
	switch tk.st {
	case stText:
		if c == '<' {
			tk.st = stTagOpen
		}
	case stTagOpen:
		switch {
		case c == '/':
			tk.st, tk.name = stEndTag, tk.name[:0]
		case c == '!':
			tk.st, tk.bang = stBang, 0
		case 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z':
			tk.st, tk.name = stTagName, append(tk.name[:0], c)
		default:
			tk.st = stText // a < that opens nothing
		}
	case stTagName:
		switch {
		case isNameByte(c):
			tk.name = append(tk.name, c)
		default:
			tk.tag = strings.ToLower(string(tk.name))
			tk.st = stInTag
			return tk.step(c)
		}
	case stInTag, stAfterAttrName:
		switch {
		case isSpace(c):
		case c == '>':
			tk.openElement(false)
		case c == '/':
			tk.st = stSelfClose
		case c == '=' && tk.st == stAfterAttrName:
			tk.st = stBeforeValue
		case isNameByte(c) || c == '@':
			tk.st, tk.name = stAttrName, append(tk.name[:0], c)
		default:
			return fmt.Errorf("%q in the start tag <%s>", c, tk.tag)
		}
	case stAttrName:
		switch {
		case isNameByte(c) || c == '@':
			tk.name = append(tk.name, c)
		default:
			tk.attr = strings.ToLower(string(tk.name))
			tk.st = stAfterAttrName
			return tk.step(c)
		}
	case stBeforeValue:
		switch {
		case isSpace(c):
		case c == '"' || c == '\'':
			tk.st, tk.quote = stAttrValue, c
		case c == '>':
			return fmt.Errorf("%s on <%s> has = and no value", tk.attr, tk.tag)
		default:
			tk.st = stUnquoted
		}
	case stAttrValue:
		if c == tk.quote {
			tk.st = stInTag
		}
	case stUnquoted:
		switch {
		case isSpace(c):
			tk.st = stInTag
		case c == '>':
			tk.openElement(false)
		}
	case stSelfClose:
		if c != '>' {
			tk.st = stInTag
			return tk.step(c)
		}
		tk.openElement(true)
	case stEndTag:
		switch {
		case isNameByte(c):
			tk.name = append(tk.name, c)
		case isSpace(c) || c == '>':
			tk.st = stEndTagRest
			return tk.step(c)
		default:
			return fmt.Errorf("%q in an end tag", c)
		}
	case stEndTagRest:
		switch {
		case isSpace(c):
		case c == '>':
			return tk.closeElement(strings.ToLower(string(tk.name)))
		default:
			return fmt.Errorf("%q in the end tag </%s>", c, tk.name)
		}
	case stBang:
		switch {
		case c == '-' && tk.bang < 2:
			tk.bang++
			if tk.bang == 2 {
				tk.st, tk.bang = stComment, 0
			}
		case c == '>':
			tk.st = stText
		default:
			tk.bang = 3 // a doctype or the like
		}
	case stComment:
		switch {
		case c == '-':
			tk.bang++
		case c == '>' && tk.bang >= 2:
			tk.st, tk.bang = stText, 0
		default:
			tk.bang = 0
		}
	case stRaw:
		end := "</" + tk.tag
		switch {
		case tk.raw < len(end) && lower(c) == end[tk.raw]:
			tk.raw++
		case tk.raw == len(end) && (isSpace(c) || c == '>'):
			tk.name = append(tk.name[:0], tk.tag...)
			tk.st, tk.raw = stEndTagRest, 0
			return tk.step(c)
		case c == '<':
			tk.raw = 1
		default:
			tk.raw = 0
		}
	}
	return nil
}

func lower(c byte) byte {
	if 'A' <= c && c <= 'Z' {
		return c + 'a' - 'A'
	}
	return c
}

func (tk *tokenizer) openElement(selfClosed bool) {
	tk.st = stText
	if selfClosed || slices.Contains(voids, tk.tag) {
		return
	}
	tk.stack = append(tk.stack, tk.tag)
	tk.depth++
	if tk.tag == "script" || tk.tag == "style" {
		tk.st, tk.raw = stRaw, 0
	}
}

func (tk *tokenizer) closeElement(tag string) error {
	tk.st = stText
	if slices.Contains(voids, tag) {
		return nil // </br> and the like: nothing to close
	}
	if tk.depth == 0 {
		return fmt.Errorf("</%s> closes an element the tree didn't open", tag)
	}
	if top := tk.stack[len(tk.stack)-1]; top != tag {
		return fmt.Errorf("</%s> closes <%s>", tag, top)
	}
	tk.stack = tk.stack[:len(tk.stack)-1]
	tk.depth--
	return nil
}
