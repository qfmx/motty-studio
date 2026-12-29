package dap

import (
	"context"
	"encoding/json"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"strings"
)

// ValidateExpression also guards Watch, which runs without a user gesture.
// Delve recognizes commands before parsing Go, even for context=watch.
func ValidateExpression(expr string) error {
	invalid := errors.New("use a Go value expression without calls or assignments (len and cap are allowed)")
	if len(expr) > 2048 {
		return invalid
	}
	fields := strings.Fields(expr)
	if len(fields) == 0 || len(fields) > 1 && (fields[0] == "dlv" || fields[0] == "call") {
		return invalid
	}
	tree, err := parser.ParseExpr(expr)
	if err != nil {
		return invalid
	}
	valid := true
	ast.Inspect(tree, func(n ast.Node) bool {
		switch x := n.(type) {
		case nil, *ast.Ident, *ast.BasicLit, *ast.SelectorExpr, *ast.IndexExpr, *ast.SliceExpr, *ast.ParenExpr, *ast.BinaryExpr, *ast.StarExpr:
		case *ast.UnaryExpr:
			valid = valid && x.Op != token.ARROW
		case *ast.CallExpr:
			id, ok := x.Fun.(*ast.Ident)
			valid = valid && ok && (id.Name == "len" || id.Name == "cap") && len(x.Args) == 1 && !x.Ellipsis.IsValid()
		default:
			valid = false
		}
		return valid
	})
	if !valid {
		return invalid
	}
	return nil
}

func (s *Session) Evaluate(ctx context.Context, stopID uint64, frameID int, expr, kind string) (Variable, error) {
	if frameID < 0 || kind != "repl" && kind != "watch" {
		return Variable{}, ErrState
	}
	if err := ValidateExpression(expr); err != nil {
		return Variable{}, err
	}
	raw, err := s.request(ctx, job{command: "evaluate", stopID: stopID}, map[string]any{"frameId": frameID, "expression": expr, "context": kind})
	if err != nil {
		return Variable{}, err
	}
	var body struct {
		Result *string
		Type   string
		Reference
	}
	if len(raw) > 4<<20 || json.Unmarshal(raw, &body) != nil || body.Result == nil || body.Ref < 0 || body.Named < 0 || body.Indexed < 0 {
		return Variable{}, errors.New("invalid DAP evaluate result")
	}
	return Variable{Name: expr, Type: bounded(body.Type, 256), Value: bounded(*body.Result, 4096), Reference: body.Reference, ReadOnly: true}, nil
}

var scalarBits = map[string]int{
	"int": strconv.IntSize, "int8": 8, "int16": 16, "int32": 32, "int64": 64,
	"uint": strconv.IntSize, "uint8": 8, "uint16": 16, "uint32": 32, "uint64": 64,
	"byte": 8, "rune": 32, "float32": 32, "float64": 64, "bool": 1,
}

func (v Variable) Writable() bool {
	return !v.ReadOnly && v.Ref == 0 && token.IsIdentifier(v.Name) && v.Name != "_" && len(v.Name) <= 256 && scalarBits[v.Type] > 0
}

func (v Variable) ValidLiteral(value string) bool {
	if !v.Writable() || len(value) > 128 {
		return false
	}
	if v.Type == "bool" {
		return value == "true" || value == "false"
	}
	expr, err := parser.ParseExpr(value)
	if err != nil {
		return false
	}
	unsigned := value
	if op, ok := expr.(*ast.UnaryExpr); ok && (op.Op == token.SUB || op.Op == token.ADD) {
		expr = op.X
		unsigned = value[1:]
	}
	lit, ok := expr.(*ast.BasicLit)
	if !ok || lit.Value != unsigned {
		return false
	}
	bits := scalarBits[v.Type]
	switch {
	case strings.HasPrefix(v.Type, "float"):
		if lit.Kind != token.FLOAT && lit.Kind != token.INT {
			return false
		}
		_, err = strconv.ParseFloat(value, bits)
	case strings.HasPrefix(v.Type, "uint") || v.Type == "byte":
		_, err = strconv.ParseUint(value, 0, bits)
	default:
		_, err = strconv.ParseInt(value, 0, bits)
	}
	return err == nil
}

// SetVariable is not an inspection. A timed-out request remains correlated
// and excludes other writes and resume until a response or disconnect.
func (s *Session) SetVariable(ctx context.Context, stopID uint64, parent int, v Variable, value string) error {
	if parent <= 0 || !v.ValidLiteral(value) {
		return ErrState
	}
	_, err := s.request(ctx, job{command: "setVariable", write: true, stopID: stopID}, map[string]any{"variablesReference": parent, "name": v.Name, "value": value})
	if err == nil && !s.IsPaused(stopID) {
		return ErrStaleStop
	}
	return err
}
