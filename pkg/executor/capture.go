package executor

import (
	"fmt"
	"reflect"
	"regexp"
	"text/template"
	"text/template/parse"
)

// templateCapture returns the first capture group of pattern in value, or the
// whole match when pattern has no group. It returns "" when nothing matches.
func templateCapture(pattern string, value interface{}) (string, error) {
	compiled, err := regexp.Compile(pattern)
	if err != nil {
		return "", err
	}
	if value == nil {
		return "", nil
	}
	match := compiled.FindStringSubmatch(fmt.Sprint(value))
	switch len(match) {
	case 0:
		return "", nil
	case 1:
		return match[0], nil
	default:
		return match[1], nil
	}
}

// checkCapturePatterns compiles every literal pattern passed to capture, so a
// broken one is reported with the template instead of on the first event.
func checkCapturePatterns(t *template.Template) error {
	for _, defined := range t.Templates() {
		if defined.Tree == nil {
			continue
		}
		if err := checkCaptureNode(defined.Tree.Root); err != nil {
			return err
		}
	}
	return nil
}

func checkCaptureNode(node parse.Node) error {
	if node == nil || reflect.ValueOf(node).IsNil() {
		return nil
	}
	var children []parse.Node
	switch n := node.(type) {
	case *parse.ListNode:
		children = n.Nodes
	case *parse.ActionNode:
		children = []parse.Node{n.Pipe}
	case *parse.IfNode:
		children = []parse.Node{n.Pipe, n.List, n.ElseList}
	case *parse.RangeNode:
		children = []parse.Node{n.Pipe, n.List, n.ElseList}
	case *parse.WithNode:
		children = []parse.Node{n.Pipe, n.List, n.ElseList}
	case *parse.TemplateNode:
		children = []parse.Node{n.Pipe}
	case *parse.PipeNode:
		for _, command := range n.Cmds {
			children = append(children, command)
		}
	case *parse.CommandNode:
		if len(n.Args) > 1 {
			name, isName := n.Args[0].(*parse.IdentifierNode)
			pattern, isLiteral := n.Args[1].(*parse.StringNode)
			if isName && isLiteral && name.Ident == "capture" {
				if _, err := regexp.Compile(pattern.Text); err != nil {
					return fmt.Errorf("capture pattern: %w", err)
				}
			}
		}
		children = n.Args
	}
	for _, child := range children {
		if err := checkCaptureNode(child); err != nil {
			return err
		}
	}
	return nil
}
