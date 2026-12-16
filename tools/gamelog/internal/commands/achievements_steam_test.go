package commands

import (
	"encoding/json"
	"testing"

	"go.dalton.dog/gamelog/internal/model"
	"go.dalton.dog/gamelog/internal/providers/steam"
)

func TestSteamUnchanged_BlankHiddenFetchedBeforeGameAchievementsIsChanged(t *testing.T) {
	prev := &model.ArchiveRecord{}
	prev.ID, prev.Fetched = "1092790", "2026-01-01"
	prev.Achievements = []model.ArchivedAchievement{{Key: "KMOD_ALLCHALLENGES", Hidden: true}}
	prev.Raw = json.RawMessage(`{"playerstats":{"success":true}}`) // the pre-GetGameAchievements shape
	if steamUnchanged(prev, &steam.SteamOwnedGame{}) {
		t.Error("blank hidden achievement on an old-shape record must not be skipped")
	}

	// Already asked GetGameAchievements: a blank it couldn't fill isn't refetched every run.
	prev.Raw, _ = json.Marshal(steam.RecordRaw{PlayerAchievements: []byte(`{}`), GameAchievements: []byte(`{"response":{}}`)})
	if !steamUnchanged(prev, &steam.SteamOwnedGame{}) {
		t.Error("record already fetched with GetGameAchievements should be skipped")
	}

	prev.Raw = nil
	prev.Achievements[0].Description = "..."
	if !steamUnchanged(prev, &steam.SteamOwnedGame{}) {
		t.Error("already-filled record with unchanged playtime should be skipped")
	}
}
