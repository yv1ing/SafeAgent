package ledger

// Slice follows reported outputs and data references. Authorization and possible
// control inputs explain a decision but never propagate a data blast radius.
func Slice(edges []Edge, anchor string, backward bool) []Edge {
	index := make(map[string][]Edge)
	for _, edge := range edges {
		switch edge.Relation {
		case RelationAuthorizedBy:
			if backward {
				index[edge.From] = append(index[edge.From], edge)
			}
			continue
		case RelationToolContext:
			if !backward {
				continue
			}
		case RelationPriorResult, RelationReportedResult, RelationTextMatch, RelationUsedData, RelationDerivedFrom:
		default:
			continue
		}
		node := edge.From
		if backward {
			node = edge.To
		}
		index[node] = append(index[node], edge)
	}
	result := []Edge{}
	queue := []string{anchor}
	seen := map[string]bool{anchor: true}
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		for _, edge := range index[node] {
			result = append(result, edge)
			if edge.Relation == RelationAuthorizedBy || edge.Relation == RelationToolContext {
				continue
			}
			next := edge.To
			if backward {
				next = edge.From
			}
			if !seen[next] {
				seen[next] = true
				queue = append(queue, next)
			}
		}
	}
	return result
}
