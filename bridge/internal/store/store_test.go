package store_test

import (
	"errors"
	"testing"
	"time"

	"github.com/rabbitears-media/bridge/bridge/internal/db"
	"github.com/rabbitears-media/bridge/bridge/internal/db/dbtest"
	"github.com/rabbitears-media/bridge/bridge/internal/store"
)

func TestRegistration(t *testing.T) {
	s := store.New(dbtest.Open(t))
	if _, err := s.Registration(); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("empty: %v", err)
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 6_000_000, time.UTC)
	r := &store.Registration{ExtensionID: "ext", ServerURL: "https://re.test", APIKey: "k", WebhookSecret: "w", ProxySecret: "p", CreatedAt: at}
	if err := s.SaveRegistration(r); err != nil {
		t.Fatal(err)
	}
	got, err := s.Registration()
	if err != nil || *got != *r || !got.CreatedAt.Equal(at) {
		t.Fatalf("%+v %v", got, err)
	}
	if err := s.SaveRegistration(&store.Registration{ExtensionID: "other"}); !errors.Is(err, db.ErrConflict) {
		t.Fatalf("second save: %v", err)
	}
	if err := s.DeleteRegistration(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Registration(); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
	if err := s.DeleteRegistration(); err != nil {
		t.Fatalf("deleting none: %v", err)
	}
}

func TestPutManagerInsertThenReplace(t *testing.T) {
	s := store.New(dbtest.Open(t))
	created, err := s.PutManager(&store.Manager{Kind: "radarr", URL: "http://r", APIKey: "k1", QualityProfileID: 4, RootFolder: "/movies"}, "alice")
	if err != nil || !created {
		t.Fatalf("insert: %v %v", created, err)
	}
	first, err := s.Manager("radarr")
	if err != nil {
		t.Fatal(err)
	}
	if first.ID.IsZero() || first.CreatedBy != "alice" || first.ModifiedBy != "alice" || first.URL != "http://r" || first.QualityProfileID != 4 ||
		first.RootFolder != "/movies" || first.APIKey != "k1" || first.CreatedAt.IsZero() {
		t.Fatalf("%+v", first)
	}

	created, err = s.PutManager(&store.Manager{Kind: "radarr", URL: "http://r2", APIKey: "k2", QualityProfileID: 9, RootFolder: "/m2"}, "bob")
	if err != nil || created {
		t.Fatalf("replace: %v %v", created, err)
	}
	got, err := s.Manager("radarr")
	if err != nil {
		t.Fatal(err)
	}
	if got.ID != first.ID || !got.CreatedAt.Equal(first.CreatedAt) || got.CreatedBy != "alice" {
		t.Fatalf("created_* not kept: %+v vs %+v", got, first)
	}
	if got.ModifiedBy != "bob" || got.URL != "http://r2" || got.APIKey != "k2" || got.QualityProfileID != 9 || got.RootFolder != "/m2" ||
		got.ModifiedAt.Before(first.ModifiedAt) {
		t.Fatalf("not replaced: %+v", got)
	}
	all, err := s.Managers()
	if err != nil || len(all) != 1 {
		t.Fatalf("%v %v", all, err)
	}
}

func TestManagersOrderedByKind(t *testing.T) {
	s := store.New(dbtest.Open(t))
	for _, k := range []string{"sonarr", "radarr"} {
		if _, err := s.PutManager(&store.Manager{Kind: k, URL: "http://" + k, APIKey: "k", RootFolder: "/"}, "a"); err != nil {
			t.Fatal(err)
		}
	}
	all, err := s.Managers()
	if err != nil || len(all) != 2 || all[0].Kind != "radarr" || all[1].Kind != "sonarr" {
		t.Fatalf("%v %v", all, err)
	}
}

func TestManagerMissingAndDelete(t *testing.T) {
	s := store.New(dbtest.Open(t))
	if _, err := s.Manager("radarr"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("get: %v", err)
	}
	if err := s.DeleteManager("radarr"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("delete missing: %v", err)
	}
	if _, err := s.PutManager(&store.Manager{Kind: "radarr", URL: "u", APIKey: "k", RootFolder: "/"}, "a"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteManager("radarr"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Manager("radarr"); !errors.Is(err, db.ErrNotFound) {
		t.Fatalf("after delete: %v", err)
	}
}

func TestManagerKindCheck(t *testing.T) {
	s := store.New(dbtest.Open(t))
	if _, err := s.PutManager(&store.Manager{Kind: "lidarr", URL: "u", APIKey: "k", RootFolder: "/"}, "a"); err == nil {
		t.Fatal("kind lidarr stored")
	}
}

// A blank key keeps the stored one inside the transaction, so a save racing a
// remove cannot bring the removed key back.
func TestPutManagerBlankKeyKeepsTheStoredOne(t *testing.T) {
	s := store.New(dbtest.Open(t))
	blank := func(url string) error {
		_, err := s.PutManager(&store.Manager{Kind: "radarr", URL: url, QualityProfileID: 2, RootFolder: "/films"}, "b")
		return err
	}
	if err := blank("http://r"); !errors.Is(err, store.ErrNoKey) {
		t.Fatalf("none stored: %v", err)
	}
	if ms, _ := s.Managers(); len(ms) != 0 {
		t.Fatalf("stored %+v", ms[0])
	}
	if _, err := s.PutManager(&store.Manager{Kind: "radarr", URL: "http://r", APIKey: "K", QualityProfileID: 1, RootFolder: "/m"}, "a"); err != nil {
		t.Fatal(err)
	}
	if err := blank("http://r/"); err != nil {
		t.Fatal(err)
	}
	if m, _ := s.Manager("radarr"); m.APIKey != "K" || m.QualityProfileID != 2 {
		t.Fatalf("kept %+v", m)
	}
	if err := blank("http://elsewhere"); !errors.Is(err, store.ErrNewAddress) {
		t.Fatalf("new address: %v", err)
	}
	if m, _ := s.Manager("radarr"); m.URL != "http://r/" {
		t.Fatalf("changed %+v", m)
	}
	if err := s.DeleteManager("radarr"); err != nil {
		t.Fatal(err)
	}
	if err := blank("http://r/"); !errors.Is(err, store.ErrNoKey) {
		t.Fatalf("after remove: %v", err)
	}
}
