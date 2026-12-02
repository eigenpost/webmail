package api

import (
	"bytes"
	"encoding/json"
	"net/http"

	"github.com/imapio/webmail/backend/internal/config"
)

// externalEffect answers, for every outside service, whether the sign-in
// and add-account lists leave its rule anything to decide: false where they
// refuse all its addresses whatever the rule says.
func (d SettingsAdmin) externalEffect(w http.ResponseWriter, r *http.Request, _ string) {
	var signInOut, addOut map[string]bool
	if d.ExternalLists != nil {
		signInOut, addOut = d.ExternalLists(r.Context(), config.ExternalServices)
	}
	effect := make(externalEffects, len(config.ExternalServices))
	for _, name := range config.ExternalServices {
		effect[name] = externalEffect{SignIn: !signInOut[name], AddAccount: !addOut[name]}
	}
	writeJSON(w, http.StatusOK, map[string]any{"services": effect})
}

type externalEffect struct {
	SignIn     bool `json:"signIn"`
	AddAccount bool `json:"addAccount"`
}

// externalEffects are the services by name, written in the order
// config.ExternalServices lists them.
type externalEffects map[string]externalEffect

func (e externalEffects) MarshalJSON() ([]byte, error) {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, name := range config.ExternalServices {
		if i > 0 {
			b.WriteByte(',')
		}
		k, err := json.Marshal(name)
		if err != nil {
			return nil, err
		}
		v, err := json.Marshal(e[name])
		if err != nil {
			return nil, err
		}
		b.Write(k)
		b.WriteByte(':')
		b.Write(v)
	}
	b.WriteByte('}')
	return b.Bytes(), nil
}
