package providers

import (
	"context"
	"encoding/json"
	"net/http"
)

// Models lists the IDs of the models the account offers.
func (a *Account) Models(ctx context.Context) ([]string, error) {
	token, err := a.Token()
	if err != nil {
		return nil, err
	}
	list := a.Provider.Models
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, list.URL, nil)
	if err != nil {
		return nil, err
	}
	token.SetAuthHeader(req)
	failed := a.said("models_failed")
	res, err := a.web.Do(req)
	if err != nil {
		return nil, failed
	}
	defer res.Body.Close()
	var answer map[string]any
	if res.StatusCode != http.StatusOK || json.NewDecoder(res.Body).Decode(&answer) != nil {
		return nil, failed
	}
	listed, _ := answer[list.List].([]any)
	var ids []string
	for _, item := range listed {
		model, _ := item.(map[string]any)
		if id, ok := model[list.ID].(string); ok && id != "" && has(model, list.Where) {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// has says whether model has each of fields.
func has(model map[string]any, fields map[string]string) bool {
	for field, value := range fields {
		if model[field] != value {
			return false
		}
	}
	return true
}
