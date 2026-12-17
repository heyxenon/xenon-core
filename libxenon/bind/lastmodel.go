package bind

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/heyxenon/xenon-core/libxenon/thinking"
)

// lastModels are the models each account or cloud provider answered with
// last, by provider, so the Model page names them and choosing one again
// picks the same model.
func (x *Xenon) lastModels() map[string]string {
	last := map[string]string{}
	if saved, err := os.ReadFile(x.lastModelsFile()); err == nil {
		_ = json.Unmarshal(saved, &last) // a damaged file only forgets them
	}
	return last
}

// rememberModel keeps m as its provider's last model. If it can't, the row
// shows the provider's name and choosing it takes the provider's first model.
func (x *Xenon) rememberModel(m thinking.Model) {
	last := x.lastModels()
	last[m.Provider] = m.Name
	if saved, err := json.Marshal(last); err == nil {
		_ = os.WriteFile(x.lastModelsFile(), saved, 0o600)
	}
}

func (x *Xenon) lastModelsFile() string {
	return filepath.Join(x.dir, "last-models.json")
}
