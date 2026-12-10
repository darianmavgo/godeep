package godev

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"godeep/fs/hostdir"
	"godeep/pkg/settings"
)

// secrets is to API keys what keys is to the dev SSH keys: this host's
// godeep.db (namespace secrets) is where they live. It takes the known
// ones from this host's environment, writes them into the image
// (apps/sh/secrets/secrets.json, gitignored, embedded; godeep folds it
// into its own godeep.db), and into GODEEPDATA's godeep.db when it is
// mounted here. Newer wins everywhere, so a key changed in godeep stays.
func init() {
	add("secrets", "API keys (ANTHROPIC_API_KEY, XAI_API_KEY, GEMINI_API_KEY) from this host's environment into its godeep.db, the image (apps/sh/secrets/) and GODEEPDATA's godeep.db; names only are printed", func(r *Run, _ []string) error {
		_, err := r.secrets()
		return err
	})
}

const imageSecretsFile = "apps/sh/secrets/secrets.json"

func (r *Run) secrets() (map[string]settings.SecretCopy, error) {
	st := r.vars.store
	if st == nil {
		return nil, errors.New("this host has no data directory for godeep.db")
	}
	host, _ := os.Hostname()
	for _, k := range settings.KnownSecrets {
		v := strings.TrimSpace(os.Getenv(k.Name))
		if v == "" {
			continue
		}
		cur, _, err := st.Secret(r.ctx, k.Name)
		if err != nil {
			return nil, err
		}
		if cur != v {
			if err := st.PutSecret(r.ctx, k.Name, v, "env on "+host); err != nil {
				return nil, err
			}
			fmt.Fprintf(os.Stderr, "secrets: %s from the environment\n", k.Name)
		}
	}
	// GODEEPDATA first: one changed in godeep there (secrets set) comes
	// back here before going out again.
	data := r.godeepDataStore()
	if data != nil {
		theirs, err := data.ExportSecrets(r.ctx)
		if err != nil {
			return nil, err
		}
		if got, err := st.MergeSecrets(r.ctx, theirs, ""); err != nil {
			return nil, err
		} else if len(got) > 0 {
			fmt.Fprintf(os.Stderr, "secrets: %s from %s\n", strings.Join(got, ", "), data.Path())
		}
	}
	all, err := st.ExportSecrets(r.ctx)
	if err != nil {
		return nil, err
	}
	if data != nil {
		if got, err := data.MergeSecrets(r.ctx, all, ""); err != nil {
			return nil, err
		} else if len(got) > 0 {
			fmt.Fprintf(os.Stderr, "secrets: %s into %s\n", strings.Join(got, ", "), data.Path())
		}
	}
	b, err := json.MarshalIndent(all, "", "  ")
	if err != nil {
		return nil, err
	}
	if len(all) == 0 {
		b = []byte("{}")
	}
	if err := writeIfChanged(r.Path(imageSecretsFile), append(b, '\n'), 0o600); err != nil {
		return nil, err
	}
	var names []string
	for _, k := range settings.KnownSecrets {
		if _, ok := all[k.Name]; ok {
			names = append(names, k.Name)
		} else {
			names = append(names, k.Name+" (not set: "+k.Get+")")
		}
	}
	fmt.Fprintf(os.Stderr, "secrets: %s\n", strings.Join(names, ", "))
	return all, nil
}

// godeepDataStore is GODEEPDATA's godeep.db when the volume is mounted
// here, else nil: at GODEEPDATA_MNT when it is set, otherwise at its
// default (/Volumes/GODEEPDATA) or /mnt/godeepdata (Omarchy).
func (r *Run) godeepDataStore() *settings.Store {
	mnt, from := r.vars.lookup(r, "GODEEPDATA_MNT")
	places := []string{mnt}
	if from == "default" {
		places = append(places, "/mnt/godeepdata")
	}
	for _, mnt := range places {
		if mnt == "" {
			continue
		}
		if _, err := os.Stat(filepath.Join(mnt, settings.File)); err != nil {
			continue
		}
		vol, err := hostdir.Open(mnt)
		if err != nil {
			continue
		}
		return settings.Open(vol)
	}
	return nil
}
