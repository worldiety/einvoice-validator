package pdf

import (
	"bytes"
	"errors"
	"iter"
)

// Operation is an operator of a content stream with its operands.
type Operation struct {
	Operator string
	Operands []Object
	// Inline is set for the BI operator and holds the inline image.
	Inline *InlineImage
	// Offset of the operator in the content stream.
	Offset int
}

// InlineImage is an inline image (BI … ID … EI) of a content stream.
type InlineImage struct {
	Dict Dict
	Data []byte
}

// maxOperands bounds the operands collected for one operator.
const maxOperands = 1 << 16

// ContentOperations tokenizes a content stream. Inline images are
// reported as a single operation with operator "BI". Syntax errors end the
// iteration with a non-nil error after all operations before the error
// have been yielded. maxDepth bounds the nesting of arrays and
// dictionaries; 0 selects the default.
func ContentOperations(data []byte, maxDepth int) iter.Seq2[Operation, error] {
	return func(yield func(Operation, error) bool) {
		p := newParser(data, 0, maxDepth)
		p.refs = false
		var operands []Object
		for {
			p.skipWS()
			if p.pos >= len(data) {
				return
			}
			start := p.pos
			obj, err := p.parseObject()
			if err == errKeyword {
				op := Operation{Operator: string(p.keyword), Operands: operands, Offset: start}
				operands = nil
				if op.Operator == "BI" {
					img, err := parseInlineImage(p)
					if err != nil {
						yield(Operation{}, err)
						return
					}
					op.Inline = img
				}
				if !yield(op, nil) {
					return
				}
				continue
			}
			if err != nil {
				var le *LimitError
				if errors.As(err, &le) || p.pos >= len(data) {
					yield(Operation{}, err)
					return
				}
				// skip the offending token
				if p.pos == start {
					p.pos++
				}
				continue
			}
			if len(operands) < maxOperands {
				operands = append(operands, obj)
			}
		}
	}
}

func parseInlineImage(p *parser) (*InlineImage, error) {
	dict := Dict{}
	for {
		p.skipWS()
		if p.pos >= len(p.data) {
			return nil, &SyntaxError{Offset: int64(p.pos), Msg: "inline image without ID"}
		}
		if p.data[p.pos] != '/' {
			obj, err := p.parseObject()
			if err == errKeyword && string(p.keyword) == "ID" {
				break
			}
			if err != nil && err != errKeyword {
				return nil, err
			}
			_ = obj
			continue
		}
		p.pos++
		key, err := p.parseName()
		if err != nil {
			return nil, err
		}
		val, err := p.parseObject()
		if err == errKeyword {
			if string(p.keyword) == "ID" {
				dict[key.(Name)] = Null{}
				break
			}
			continue
		}
		if err != nil {
			return nil, err
		}
		dict[key.(Name)] = val
	}
	// a single white-space character follows ID
	if p.pos < len(p.data) && isWhite(p.data[p.pos]) {
		p.pos++
	}
	start := p.pos
	if l, ok := AsInt(dict.Get("L")); ok && l >= 0 && int64(start)+l <= int64(len(p.data)) {
		q := start + int(l)
		rest := p.data[q:]
		trim := bytes.TrimLeft(rest, " \t\r\n\f\x00")
		if bytes.HasPrefix(trim, []byte("EI")) {
			p.pos = q + (len(rest) - len(trim)) + 2
			return &InlineImage{Dict: dict, Data: p.data[start:q]}, nil
		}
	}
	for i := start; i+1 < len(p.data); i++ {
		if p.data[i] == 'E' && p.data[i+1] == 'I' && (i == start || isWhite(p.data[i-1])) && (i+2 == len(p.data) || isWhite(p.data[i+2]) || isDelim(p.data[i+2])) {
			end := i
			if end > start && isWhite(p.data[end-1]) {
				end--
			}
			p.pos = i + 2
			return &InlineImage{Dict: dict, Data: p.data[start:end]}, nil
		}
	}
	return nil, &SyntaxError{Offset: int64(start), Msg: "inline image without EI"}
}
