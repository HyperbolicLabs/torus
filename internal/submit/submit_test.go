package submit

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestSaveReceipt(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "torus")
	for _, id := range []string{"a", "b"} {
		if _, err := SaveReceipt(dir, Receipt{ID: id, ManageToken: "tmt_x"}); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "receipts.jsonl")
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want 0600", fi.Mode().Perm())
	}
	f, _ := os.Open(path)
	defer f.Close()
	var n int
	for sc := bufio.NewScanner(f); sc.Scan(); n++ {
		var r Receipt
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
	}
	if n != 2 {
		t.Errorf("receipts = %d, want 2", n)
	}
}
