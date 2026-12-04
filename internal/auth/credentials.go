package auth

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// CredentialsFile is the file, in the CLI's config directory, that holds
// one token per site.
const CredentialsFile = "credentials.json"

// Credential is what the CLI keeps for one site.
type Credential struct {
	Token     string    `json:"token"`
	User      User      `json:"user"`
	Owner     Owner     `json:"owner"`
	ExpiresAt time.Time `json:"expires_at"`
}

// credentials is the file's format. Keying by site lets production and
// staging tokens live side by side.
type credentials struct {
	Sites map[string]Credential `json:"sites"`
}

// LoadCredential returns the credential stored in dir for site, or nil if
// there is none.
func LoadCredential(dir, site string) (*Credential, error) {
	f, err := load(dir)
	if err != nil {
		return nil, err
	}
	c, ok := f.Sites[site]
	if !ok || c.Token == "" {
		return nil, nil
	}
	return &c, nil
}

// Sites lists the sites dir holds a credential for.
func Sites(dir string) ([]string, error) {
	f, err := load(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for s := range f.Sites {
		out = append(out, s)
	}
	return out, nil
}

// SaveCredential stores c for site in dir, keeping other sites' credentials.
func SaveCredential(dir, site string, c Credential) error {
	f, err := load(dir)
	if err != nil {
		return err
	}
	f.Sites[site] = c
	return store(dir, f)
}

// DeleteCredential removes site's credential from dir and reports whether
// there was one. The file goes away with its last credential.
func DeleteCredential(dir, site string) (bool, error) {
	f, err := load(dir)
	if err != nil {
		return false, err
	}
	if _, ok := f.Sites[site]; !ok {
		return false, nil
	}
	delete(f.Sites, site)
	if len(f.Sites) == 0 {
		if err := os.Remove(filepath.Join(dir, CredentialsFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return true, err
		}
		return true, nil
	}
	return true, store(dir, f)
}

func load(dir string) (*credentials, error) {
	f := &credentials{}
	b, err := os.ReadFile(filepath.Join(dir, CredentialsFile))
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, err
	default:
		if err := json.Unmarshal(b, f); err != nil {
			return nil, errors.New(filepath.Join(dir, CredentialsFile) + ": " + err.Error())
		}
	}
	if f.Sites == nil {
		f.Sites = map[string]Credential{}
	}
	return f, nil
}

// store writes f atomically (a temporary file renamed into place), readable
// by the owner only, in a directory only the owner can enter.
func store(dir string, f *credentials) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".credentials-*.json") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // after a successful rename, a no-op
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(dir, CredentialsFile))
}
