package rotation

import (
	"testing"
	"time"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/models"
)

func TestCanPlayAtCurrentTime(t *testing.T) {
	morning := time.Date(2024, 1, 1, 9, 0, 0, 0, time.UTC) // slot=2 (manhã)

	cases := []struct {
		name      string
		timeSlots int
		want      bool
	}{
		{"máscara zero nunca toca", 0, false},
		{"máscara 'todos' sempre toca", 15, true},
		{"slot correto (manhã) toca", 2, true},
		{"slot errado (noite) não toca", 8, false},
		{"máscara combinada incluindo manhã toca", 2 | 8, true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CanPlayAtCurrentTime(tc.timeSlots, morning)
			if got != tc.want {
				t.Errorf("CanPlayAtCurrentTime(%d) = %v, want %v", tc.timeSlots, got, tc.want)
			}
		})
	}
}

func TestWeightedPickAndRemove_RespectsInactiveWeight(t *testing.T) {
	pool := []models.Song{
		{ID: 1, Artist: "A", Rotation: "inativo"},
		{ID: 2, Artist: "B", Rotation: "inativo"},
	}

	// Todas inativas (peso 0): nunca deve ser escolhida, só descartada uma
	// por chamada — sem loop infinito, sem pânico.
	song, remaining := WeightedPickAndRemove(pool)
	if song != nil {
		t.Fatalf("esperava nil (nenhuma música ativa), obteve %+v", song)
	}
	if len(remaining) != 1 {
		t.Fatalf("esperava 1 restante após descartar uma inativa, obteve %d", len(remaining))
	}
}

func TestWeightedPickAndRemove_AlwaysPicksFromNonZeroWeight(t *testing.T) {
	pool := []models.Song{
		{ID: 1, Artist: "A", Rotation: "inativo"},
		{ID: 2, Artist: "B", Rotation: "ultrapesada"},
	}

	for i := 0; i < 50; i++ {
		song, remaining := WeightedPickAndRemove(pool)
		if song == nil {
			t.Fatalf("esperava sempre conseguir escolher a música de peso > 0")
		}
		if song.ID != 2 {
			t.Fatalf("esperava sempre escolher a música id=2 (única com peso > 0), escolheu id=%d", song.ID)
		}
		if len(remaining) != 1 {
			t.Fatalf("esperava 1 restante, obteve %d", len(remaining))
		}
	}
}

func TestApplyVoteShift(t *testing.T) {
	cases := []struct {
		name         string
		rotation     config.RotationType
		shift        int
		likes        int
		dislikes     int
		wantRotation config.RotationType
		wantShift    int
	}{
		{"saldo abaixo do limiar não desloca", config.RotationNormal, 0, 2, 0, config.RotationNormal, 0},
		{"3 curtidas líquidas sobe um degrau", config.RotationNormal, 0, 3, 0, config.RotationPesado, 1},
		{"6 curtidas líquidas sobe dois degraus", config.RotationNormal, 0, 6, 0, config.RotationUltrapesada, 2},
		{"3 descurtidas líquidas desce um degrau", config.RotationNormal, 0, 0, 3, config.RotationLeve, -1},
		{"não desce abaixo de ultraleve", config.RotationUltraleve, 0, 0, 30, config.RotationUltraleve, 0},
		{"não sobe acima de ultrapesada", config.RotationUltrapesada, 0, 30, 0, config.RotationUltrapesada, 0},
		{"inativo nunca é deslocado por voto", config.RotationInativo, 0, 12, 0, config.RotationInativo, 4},
		{"desfazer uma curtida desce de volta", config.RotationPesado, 1, 2, 0, config.RotationNormal, 0},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotRotation, gotShift := ApplyVoteShift(tc.rotation, tc.shift, tc.likes, tc.dislikes)
			if gotRotation != tc.wantRotation || gotShift != tc.wantShift {
				t.Errorf("ApplyVoteShift(%q, %d, %d, %d) = (%q, %d), want (%q, %d)",
					tc.rotation, tc.shift, tc.likes, tc.dislikes, gotRotation, gotShift, tc.wantRotation, tc.wantShift)
			}
		})
	}
}

// Votar e desfazer não pode alterar o peso, mesmo quando a música bate no
// limite dos degraus no meio do caminho.
func TestApplyVoteShift_UndoRestoresRotation(t *testing.T) {
	for _, start := range config.RotationTiers {
		for _, dir := range []int{1, -1} {
			rot, shift := start, 0
			apply := func(net int) {
				rot, shift = ApplyVoteShift(rot, shift, max(net, 0), max(-net, 0))
			}
			for n := 1; n <= 20; n++ {
				before := SongWeight(models.Song{Rotation: string(rot)})
				apply(dir * n)
				after := SongWeight(models.Song{Rotation: string(rot)})
				if (after-before)*float64(dir) < 0 {
					t.Fatalf("%s: voto %+d moveu o peso no sentido contrário (%v -> %v)", start, dir, before, after)
				}
			}
			for n := 19; n >= 0; n-- {
				apply(dir * n)
			}
			if rot != start || shift != 0 {
				t.Errorf("%s (direção %+d): após desfazer = (%q, %d), want (%q, 0)", start, dir, rot, shift, start)
			}
		}
	}
}

func TestRemoveSameArtist(t *testing.T) {
	pool := []models.Song{
		{ID: 1, Artist: "Jorge & Mateus"},
		{ID: 2, Artist: "Henrique & Juliano"},
		{ID: 3, Artist: "Jorge & Mateus"},
	}

	got := RemoveSameArtist(pool, "Jorge & Mateus")
	if len(got) != 1 || got[0].ID != 2 {
		t.Fatalf("esperava só a música id=2 sobrar, obteve %+v", got)
	}
}

func TestVoteFactor(t *testing.T) {
	if f := VoteFactor(0, 0); f != 1 {
		t.Errorf("sem votos: fator = %v, want 1", f)
	}
	if f := VoteFactor(1, 0); f <= 1 {
		t.Errorf("1 curtida deveria aumentar o peso, fator = %v", f)
	}
	if f := VoteFactor(0, 1); f >= 1 {
		t.Errorf("1 descurtida deveria reduzir o peso, fator = %v", f)
	}
	if f := VoteFactor(1000, 0); f != config.VoteWeightMaxFactor {
		t.Errorf("fator deveria saturar em %v, obteve %v", config.VoteWeightMaxFactor, f)
	}
	if f := VoteFactor(0, 1000); f != 1/config.VoteWeightMaxFactor {
		t.Errorf("fator deveria saturar em %v, obteve %v", 1/config.VoteWeightMaxFactor, f)
	}
}

func TestSongWeight_InactiveIgnoresVotes(t *testing.T) {
	if w := SongWeight(models.Song{Rotation: "inativo", LikesCount: 50}); w != 0 {
		t.Errorf("inativo deve ter peso 0 mesmo com votos, obteve %v", w)
	}
}

func TestWeightedPickAndRemove_FavorsLikedSongs(t *testing.T) {
	liked, disliked := 0, 0
	for range 4000 {
		pool := []models.Song{
			{ID: 1, Rotation: "normal", LikesCount: 3},
			{ID: 2, Rotation: "normal", DislikesCount: 3},
		}
		song, _ := WeightedPickAndRemove(pool)
		if song.ID == 1 {
			liked++
		} else {
			disliked++
		}
	}
	if liked < disliked*2 {
		t.Errorf("música curtida deveria sair bem mais vezes: curtida=%d descurtida=%d", liked, disliked)
	}
}
