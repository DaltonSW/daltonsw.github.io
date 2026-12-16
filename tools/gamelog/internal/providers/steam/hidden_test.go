package steam

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"testing"

	"go.dalton.dog/gamelog/internal/model"
	"go.dalton.dog/gamelog/internal/testutil"
)

// Keep tests off the internet.
func TestMain(m *testing.M) {
	os.Exit(testutil.RunOffline(m))
}

// Player achievements as GetPlayerAchievements reports them: hidden text blanked, the name falling back to the key.
const hiddenAchievements = `{"playerstats":{"success":true,"achievements":[
  {"apiname":"STORY_PROGRESS_1","achieved":1,"unlocktime":1700000000,"name":"Blood Artist","description":""},
  {"apiname":"KMOD_ALLCHALLENGES","achieved":0,"unlocktime":0,"name":"KMOD_ALLCHALLENGES","description":""},
  {"apiname":"PART1_PROSPECTOR","achieved":1,"unlocktime":1700000000,"name":"The Prospector","description":"api text"}
]}}`

// hiddenStub serves the achievement calls; gameAchievements answers GetGameAchievements, or 500 when empty.
func hiddenStub(t *testing.T, gameAchievements string) {
	steamStub(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/achievements":
			w.Write([]byte(hiddenAchievements))
		case "/schema":
			w.Write([]byte(`{"game":{"availableGameStats":{"achievements":[
			  {"name":"STORY_PROGRESS_1","hidden":1},{"name":"KMOD_ALLCHALLENGES","hidden":1},{"name":"PART1_PROSPECTOR","hidden":0}]}}}`))
		case "/gameachievements":
			if gameAchievements == "" {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if r.URL.Query().Get("language") != "english" {
				t.Errorf("language = %q, want english", r.URL.Query().Get("language"))
			}
			w.Write([]byte(gameAchievements))
		}
	})
}

func byKey(as []model.ArchivedAchievement) map[string]model.ArchivedAchievement {
	out := make(map[string]model.ArchivedAchievement, len(as))
	for _, a := range as {
		out[a.Key] = a
	}
	return out
}

// Fixture is a trimmed live response for Inscryption (appid 1092790), not hand-built.
func liveGameAchievements(t *testing.T) string {
	b, err := os.ReadFile("testdata/game_achievements_1092790.json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestFetchRecord_FillsHiddenFromGameAchievements(t *testing.T) {
	hiddenStub(t, liveGameAchievements(t))

	rec, err := FetchRecord(context.Background(), &SteamClient{APIKey: "k", SteamID: testSteamID64}, "1092790", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := byKey(rec.Achievements)
	if a := got["STORY_PROGRESS_1"]; a.Description != "Complete your first Deathcard." || !a.Hidden {
		t.Errorf("unlocked hidden achievement not filled: %+v", a)
	}
	if a := got["KMOD_ALLCHALLENGES"]; a.Name != "Skull Storm" || a.Description != "Complete a run with every Challenge active in Kaycee's Mod." {
		t.Errorf("locked hidden achievement not filled: %+v", a)
	}
	if a := got["PART1_PROSPECTOR"]; a.Description != "api text" {
		t.Errorf("API text must never be overwritten: %+v", a)
	}

	var raw RecordRaw
	if err := json.Unmarshal(rec.Raw, &raw); err != nil {
		t.Fatal(err)
	}
	if len(raw.PlayerAchievements) == 0 || len(raw.GameAchievements) == 0 {
		t.Errorf("raw should keep both responses verbatim: %s", rec.Raw)
	}
}

// A failed definitions call leaves the API values and no Raw, so the merge keeps the archived pair.
func TestFetchRecord_GameAchievementsFailureFallsBack(t *testing.T) {
	hiddenStub(t, "")

	rec, err := FetchRecord(context.Background(), &SteamClient{APIKey: "k", SteamID: testSteamID64}, "1092790", nil)
	if err != nil {
		t.Fatal(err)
	}
	if rec.LastError != "" || rec.Fetched == "" {
		t.Errorf("a failed definitions call must not fail the record: %+v", rec)
	}
	if a := byKey(rec.Achievements)["KMOD_ALLCHALLENGES"]; a.Description != "" || a.Name != "KMOD_ALLCHALLENGES" {
		t.Errorf("expected unchanged API values: %+v", a)
	}
	if len(rec.Raw) != 0 {
		t.Errorf("raw must be left unset so the archived one is kept: %s", rec.Raw)
	}
}

func TestGetGameAchievements_UnknownAppIsEmpty(t *testing.T) {
	steamStub(t, func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"response":{}}`)) // verbatim live answer for appid 999
	})
	defs, raw, err := (&SteamClient{}).GetGameAchievements(context.Background(), "999")
	if err != nil || len(defs) != 0 || len(raw) == 0 {
		t.Errorf("got %v, %s, %v", defs, raw, err)
	}
}
