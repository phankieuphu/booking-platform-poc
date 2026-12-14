package migrate

import (
	"testing"
	"testing/fstest"

	"github.com/rontech/booking-platform-poc/backend/migrations"
)

func TestEmbeddedMigrationsAreContiguousAndReversible(t *testing.T) {
	migs, err := Load(migrations.FS)
	if err != nil {
		t.Fatal(err)
	}
	if len(migs) < 7 {
		t.Fatalf("expected at least 7 migrations, got %d", len(migs))
	}
	for _, m := range migs {
		if m.Down == "" {
			t.Errorf("migration %04d_%s has no down script", m.Version, m.Name)
		}
	}
}

func TestLoadRejectsGapsAndMissingUp(t *testing.T) {
	gap := fstest.MapFS{"0001_a.up.sql": {Data: []byte("SELECT 1")}, "0003_c.up.sql": {Data: []byte("SELECT 1")}}
	if _, err := Load(gap); err == nil {
		t.Fatal("gap must be rejected")
	}
	noUp := fstest.MapFS{"0001_a.down.sql": {Data: []byte("SELECT 1")}}
	if _, err := Load(noUp); err == nil {
		t.Fatal("missing up must be rejected")
	}
}
