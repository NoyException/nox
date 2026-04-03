package agent

import (
	"sort"
	"strings"
)

func sortedTurnBundles(bundles []TurnBundle) []TurnBundle {
	if len(bundles) == 0 {
		return nil
	}
	out := make([]TurnBundle, len(bundles))
	copy(out, bundles)
	sort.Slice(out, func(i, j int) bool { return out[i].Turn < out[j].Turn })
	return out
}

func latestAssistantBundleTurn(bundles []TurnBundle) uint64 {
	var latest uint64
	for _, bundle := range bundles {
		if strings.TrimSpace(bundle.AssistantReply) == "" {
			continue
		}
		if bundle.Turn > latest {
			latest = bundle.Turn
		}
	}
	return latest
}

func filterNonEmpty(items []string) []string {
	if len(items) == 0 {
		return nil
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
