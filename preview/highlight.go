package preview

import (
	"strings"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
)

// HighlightCode tokenizes code using chroma/v2 matched by filenameOrLang and
// returns 1-based StyledLines carrying semantic palette roles.
func HighlightCode(filenameOrLang, code string) []StyledLine {
	if code == "" {
		return nil
	}
	code = strings.ReplaceAll(code, "\t", "    ")
	lexer := lexers.Match(filenameOrLang)
	if lexer == nil {
		lexer = lexers.Get(filenameOrLang)
	}
	if lexer == nil {
		return plainStyledLines(code)
	}
	lexer = chroma.Coalesce(lexer)
	it, err := lexer.Tokenise(nil, code)
	if err != nil {
		return plainStyledLines(code)
	}
	var out []StyledLine
	var cur []Span
	lineNum := 1
	flush := func() {
		out = append(out, StyledLine{SourceLine: lineNum, OrigLine: lineNum, Spans: cur})
		cur = nil
		lineNum++
	}
	for tok := it(); tok != chroma.EOF; tok = it() {
		role := chromaRole(tok.Type)
		parts := strings.Split(tok.Value, "\n")
		for i, part := range parts {
			if i > 0 {
				flush()
			}
			if part != "" {
				cur = appendStyledChunk(cur, Span{Text: part, Role: role}, part)
			}
		}
	}
	if len(cur) > 0 || len(out) == 0 {
		flush()
	}
	return out
}

func plainStyledLines(code string) []StyledLine {
	raw := strings.Split(code, "\n")
	out := make([]StyledLine, len(raw))
	for i, s := range raw {
		ln := i + 1
		var spans []Span
		if s != "" {
			spans = []Span{{Text: s, Role: RolePlain}}
		}
		out[i] = StyledLine{SourceLine: ln, OrigLine: ln, Spans: spans}
	}
	return out
}

var exactChromaRoles = map[chroma.TokenType]Role{
	chroma.NameClass:         RoleType,
	chroma.NameBuiltinPseudo: RoleType,
	chroma.KeywordType:       RoleType,
	chroma.NameNamespace:     RoleType,
	chroma.NameFunction:      RoleFunc,
	chroma.NameFunctionMagic: RoleFunc,
	chroma.NameBuiltin:       RoleFunc,
	chroma.NameTag:           RoleTag,
	chroma.NameAttribute:     RoleAttr,
	chroma.GenericError:      RoleError,
	chroma.Error:             RoleError,
}

func chromaRole(tt chroma.TokenType) Role {
	if r, ok := exactChromaRoles[tt]; ok {
		return r
	}
	switch {
	case tt.InCategory(chroma.Comment):
		return RoleComment
	case tt.InCategory(chroma.Keyword):
		return RoleKeyword
	case tt.InSubCategory(chroma.LiteralNumber):
		return RoleNumber
	case tt.InSubCategory(chroma.LiteralString):
		return RoleString
	case tt.InCategory(chroma.Operator) || tt.InCategory(chroma.Punctuation):
		return RoleOperator
	default:
		return RolePlain
	}
}
