package schema

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// docs holds what the source of the configuration's types says in words.
type docs struct {
	// fields has the doc comment of every field, by `Type.Field`.
	fields map[string]string

	// values has the constants of every named string type, in the order
	// of the source.
	values map[string][]string
}

// readDocs reads the doc comments and constants of the types. Source that
// doesn't parse describes nothing, and the tests of this package notice.
func readDocs(source string) *docs {
	found := &docs{fields: map[string]string{}, values: map[string][]string{}}

	parsed, parseErr := parser.ParseFile(token.NewFileSet(), "types.go", source, parser.ParseComments)
	if parseErr != nil {
		return found
	}

	for _, declaration := range parsed.Decls {
		general, isGeneral := declaration.(*ast.GenDecl)
		if !isGeneral {
			continue
		}

		for _, spec := range general.Specs {
			switch spec := spec.(type) {
			case *ast.TypeSpec:
				found.readType(spec)
			case *ast.ValueSpec:
				found.readValues(spec)
			}
		}
	}

	return found
}

// readType keeps the comments of a struct's fields.
func (found *docs) readType(spec *ast.TypeSpec) {
	fields, isStruct := spec.Type.(*ast.StructType)
	if !isStruct {
		return
	}

	for _, field := range fields.Fields.List {
		for _, name := range field.Names {
			found.fields[spec.Name.Name+"."+name.Name] = paragraph(field.Doc.Text())
		}
	}
}

// readValues keeps the constants of a named string type.
func (found *docs) readValues(spec *ast.ValueSpec) {
	kind, isNamed := spec.Type.(*ast.Ident)
	if !isNamed {
		return
	}

	for _, value := range spec.Values {
		literal, isLiteral := value.(*ast.BasicLit)
		if !isLiteral || literal.Kind != token.STRING {
			continue
		}

		if text, unquoteErr := strconv.Unquote(literal.Value); unquoteErr == nil {
			found.values[kind.Name] = append(found.values[kind.Name], text)
		}
	}
}

// field returns the description of a key: the doc comment of its field,
// which starts with the key as the file spells it and not as Go does.
func (found *docs) field(kind, field, key string) string {
	text := found.fields[kind+"."+field]
	if rest, startsWithName := strings.CutPrefix(text, field+" "); startsWithName {
		return key + " " + rest
	}

	return text
}

// paragraph joins the lines of a comment, which are wrapped for the source
// and not for an editor's tooltip. Paragraphs stay apart.
func paragraph(comment string) string {
	paragraphs := strings.Split(strings.TrimSpace(comment), "\n\n")
	for index, text := range paragraphs {
		paragraphs[index] = strings.Join(strings.Fields(text), " ")
	}

	return strings.Join(paragraphs, "\n\n")
}
