package provider

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
)

func (endpoint EndpointSpec) DiscoveryURL(baseURL string) string {
	if endpoint.Discovery.Path == "" {
		return ""
	}
	base := strings.TrimRight(firstNonEmpty(baseURL, endpoint.BaseURL), "/")
	return base + "/" + strings.TrimLeft(endpoint.Discovery.Path, "/")
}

// ModelPage is one page of an upstream model listing together with the query that requests the
// next page. Next is empty on the last page.
type ModelPage struct {
	Names []string
	Next  url.Values
}

// ParseModelPage reads one listing page and the provider-specific continuation token.
func ParseModelPage(shape DiscoveryShape, payload []byte) (ModelPage, error) {
	var root struct {
		Data          []map[string]any `json:"data"`
		Models        []map[string]any `json:"models"`
		HasMore       bool             `json:"has_more"`
		LastID        string           `json:"last_id"`
		NextPageToken string           `json:"nextPageToken"`
	}
	if err := json.Unmarshal(payload, &root); err != nil {
		return ModelPage{}, err
	}
	result := ModelPage{Names: []string{}}
	add := func(value string) {
		value = strings.TrimPrefix(value, "models/")
		if value != "" {
			result.Names = append(result.Names, value)
		}
	}
	switch shape {
	case DiscoveryOpenAI, DiscoveryAnthropic:
		if root.Data == nil {
			return ModelPage{}, errors.New("the model listing has no data array")
		}
		for _, entry := range root.Data {
			add(text(entry["id"]))
		}
		if root.HasMore {
			last := root.LastID
			if last == "" && len(root.Data) > 0 {
				last = text(root.Data[len(root.Data)-1]["id"])
			}
			if last != "" {
				result.Next = url.Values{}
				if shape == DiscoveryAnthropic {
					result.Next.Set("after_id", last)
				} else {
					result.Next.Set("after", last)
				}
			}
		}
	case DiscoveryGemini:
		if root.Models == nil {
			return ModelPage{}, errors.New("the model listing has no models array")
		}
		for _, entry := range root.Models {
			add(text(entry["name"]))
		}
		if root.NextPageToken != "" {
			result.Next = url.Values{"pageToken": []string{root.NextPageToken}}
		}
	default:
		return ModelPage{}, errors.New("unknown model listing shape")
	}
	return result, nil
}

func text(value any) string {
	result, _ := value.(string)
	return result
}
