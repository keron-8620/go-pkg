package serializer

import (
	"bytes"
	"fmt"

	"github.com/goccy/go-yaml/ast"
)

// yamlMayContainAlias 是别名检查的快速预判。
//
// YAML 别名语法必须以 "*" 开头，因此输入中没有 "*" 时不可能出现别名；此时
// 可跳过整棵 AST 的锚点/别名遍历。引号或注释里的 "*" 只会造成一次多余的
// 遍历，不会漏检。
func yamlMayContainAlias(data []byte) bool {
	return bytes.IndexByte(data, '*') >= 0
}

// validateYAMLExpansion 估算 YAML 锚点/别名展开后的节点数与标量字节数。
//
// 不含别名的文档直接返回 nil；含别名时从 AST 计算最坏展开规模，分别超过
// limit/byteLimit 返回包装了 ErrYAMLExpansionTooLarge 的错误。该检查在
// NodeToValue 之前执行，避免 goccy 在解码阶段才分配出指数级内存。
//
// YAML 1.2 允许同名锚点重定义，别名绑定的是“在它之前最近定义的”锚点，而
// 不是文档中最后一个同名锚点。计数因此严格按文档顺序维护 name 到当前锚点
// 的绑定：锚点定义时按当时可见的绑定计算并缓存其展开成本，别名只使用自己
// 位置上的绑定。这样既不会把重定义前的别名错算到新定义上，也不会让
// “大锚点 + 末尾重定义”绕过节点数上限。
func validateYAMLExpansion(node ast.Node, limit int, byteLimit int64) error {
	if node == nil || limit <= 0 || byteLimit <= 0 {
		return nil
	}

	counter := &yamlExpansionCounter{
		bindings:  make(map[string]*ast.AnchorNode),
		expanded:  make(map[*ast.AnchorNode]yamlExpansionCost),
		visiting:  make(map[*ast.AnchorNode]struct{}),
		limit:     int64(limit),
		byteLimit: byteLimit,
	}
	cost := counter.cost(node)
	if !counter.hasAlias {
		return nil
	}
	if cost.nodes > int64(limit) {
		return fmt.Errorf("node limit exceeded, limit=%d: %w", limit, ErrYAMLExpansionTooLarge)
	}
	if cost.aliasBytes > byteLimit {
		return fmt.Errorf("expansion bytes exceeded, limit=%d: %w", byteLimit, ErrYAMLExpansionTooLarge)
	}

	return nil
}

// yamlExpansionCost 是一次展开的估算成本。
//
// allBytes 是整棵子树（含别名展开）的标量字节数，用于别名真正展开锚点时
// 的字节预算；aliasBytes 只累计由别名展开带入的字节，普通文档没有别名时
// 不受字节预算影响。
type yamlExpansionCost struct {
	nodes      int64
	allBytes   int64
	aliasBytes int64
}

// yamlExpansionCounter 计算 AST 展开后的估算节点数与标量字节数。
type yamlExpansionCounter struct {
	bindings  map[string]*ast.AnchorNode
	expanded  map[*ast.AnchorNode]yamlExpansionCost
	visiting  map[*ast.AnchorNode]struct{}
	hasAlias  bool
	limit     int64
	byteLimit int64
}

// addNodes 在超过 limit 后立即饱和，避免大文档计数溢出。
func (c *yamlExpansionCounter) addNodes(a, b int64) int64 {
	if a > c.limit || b > c.limit-a {
		return c.limit + 1
	}

	return a + b
}

// addBytes 在超过 byteLimit 后立即饱和，避免大文档计数溢出。
func (c *yamlExpansionCounter) addBytes(a, b int64) int64 {
	if a > c.byteLimit || b > c.byteLimit-a {
		return c.byteLimit + 1
	}

	return a + b
}

func (c *yamlExpansionCounter) addCost(a, b yamlExpansionCost) yamlExpansionCost {
	return yamlExpansionCost{
		nodes:      c.addNodes(a.nodes, b.nodes),
		allBytes:   c.addBytes(a.allBytes, b.allBytes),
		aliasBytes: c.addBytes(a.aliasBytes, b.aliasBytes),
	}
}

func (c *yamlExpansionCounter) cost(node ast.Node) yamlExpansionCost {
	if node == nil {
		return yamlExpansionCost{}
	}

	switch n := node.(type) {
	case *ast.DocumentNode:
		return c.cost(n.Body)
	case *ast.CommentGroupNode, *ast.DirectiveNode:
		return yamlExpansionCost{}
	case *ast.MappingNode:
		cost := yamlExpansionCost{nodes: 1}
		for _, value := range n.Values {
			cost = c.addCost(cost, c.cost(value))
		}

		return cost
	case *ast.MappingValueNode:
		return c.addCost(c.cost(n.Key), c.cost(n.Value))
	case *ast.MappingKeyNode:
		return c.cost(n.Value)
	case *ast.SequenceNode:
		cost := yamlExpansionCost{nodes: 1}
		for _, value := range n.Values {
			cost = c.addCost(cost, c.cost(value))
		}

		return cost
	case *ast.AnchorNode:
		name := yamlNodeTokenValue(n.Name)
		if name != "" {
			// 后出现的同名锚点覆盖旧绑定；别名只看到自己之前最近的这个。
			c.bindings[name] = n
		}
		valueCost, ok := c.expanded[n]
		if !ok {
			c.visiting[n] = struct{}{}
			valueCost = c.cost(n.Value)
			delete(c.visiting, n)
			c.expanded[n] = valueCost
		}

		return yamlExpansionCost{
			nodes:      c.addNodes(1, valueCost.nodes),
			allBytes:   valueCost.allBytes,
			aliasBytes: valueCost.aliasBytes,
		}
	case *ast.AliasNode:
		c.hasAlias = true

		name := yamlNodeTokenValue(n.Value)
		if name == "" {
			return yamlExpansionCost{nodes: 1}
		}
		anchor := c.bindings[name]
		if anchor == nil {
			// 前向引用在 YAML 中非法，交给解码器报错；这里按最小成本计。
			return yamlExpansionCost{nodes: 1}
		}
		if _, ok := c.visiting[anchor]; ok {
			// 递归别名：goccy 解码会失败或截断，这里按最小成本计，避免死循环。
			return yamlExpansionCost{nodes: 1}
		}
		anchorCost, ok := c.expanded[anchor]
		if !ok {
			return yamlExpansionCost{nodes: 1}
		}

		return yamlExpansionCost{
			nodes:      c.addNodes(1, anchorCost.nodes),
			allBytes:   anchorCost.allBytes,
			aliasBytes: anchorCost.allBytes,
		}
	case *ast.TagNode:
		valueCost := c.cost(n.Value)

		return yamlExpansionCost{
			nodes:      c.addNodes(1, valueCost.nodes),
			allBytes:   valueCost.allBytes,
			aliasBytes: valueCost.aliasBytes,
		}
	case *ast.LiteralNode:
		valueCost := c.cost(n.Value)

		return yamlExpansionCost{
			nodes:      c.addNodes(1, valueCost.nodes),
			allBytes:   valueCost.allBytes,
			aliasBytes: valueCost.aliasBytes,
		}
	case *ast.StringNode:
		return yamlExpansionCost{nodes: 1, allBytes: int64(len(n.Value))}
	case *ast.IntegerNode, *ast.FloatNode, *ast.BoolNode, *ast.NullNode,
		*ast.InfinityNode, *ast.NanNode, *ast.MergeKeyNode:
		return yamlExpansionCost{nodes: 1, allBytes: int64(len(yamlNodeTokenValue(node)))}
	default:
		return yamlExpansionCost{nodes: 1}
	}
}

// yamlNodeTokenValue 返回节点 token 的原始值；nil 安全。
func yamlNodeTokenValue(node ast.Node) string {
	if node == nil {
		return ""
	}
	tk := node.GetToken()
	if tk == nil {
		return ""
	}

	return tk.Value
}
