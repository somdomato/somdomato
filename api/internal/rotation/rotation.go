// Package rotation implementa o sorteio ponderado de músicas do AutoDJ.
// Porta direta de src/lib/rotation.ts — mesmos pesos, mesma semântica de
// timeSlots (bitmask de horário do dia).
package rotation

import (
	"math"
	"math/rand"
	"time"

	"github.com/somdomato/somdomato/api/config"
	"github.com/somdomato/somdomato/api/models"
)

// CanPlayAtCurrentTime replica canPlayAtCurrentTime(): true se o bit do
// horário atual estiver setado na máscara timeSlots da música.
func CanPlayAtCurrentTime(timeSlots int, now time.Time) bool {
	if timeSlots == 0 {
		return false
	}
	if timeSlots == int(config.SlotTodos) {
		return true
	}

	hour := now.Hour()
	var slot config.TimeSlot
	switch {
	case hour >= 0 && hour < 6:
		slot = config.SlotMadrugada
	case hour >= 6 && hour < 12:
		slot = config.SlotManha
	case hour >= 12 && hour < 18:
		slot = config.SlotTarde
	default:
		slot = config.SlotNoite
	}
	return timeSlots&int(slot) != 0
}

// SongWeight é o peso efetivo de uma música no sorteio: o peso do degrau de
// rotação multiplicado por VoteFactor. Assim cada curtida/descurtida já
// muda a chance da música imediatamente, sem esperar o saldo cruzar
// config.VoteRotationThreshold e trocar de degrau (ApplyVoteShift).
func SongWeight(song models.Song) float64 {
	rt := config.RotationType(song.Rotation)
	if rt == "" {
		rt = config.RotationNormal
	}
	base := config.RotationWeights[rt]
	if base <= 0 {
		return 0 // "inativo" continua fora do sorteio, votos não reativam
	}
	return float64(base) * VoteFactor(song.LikesCount, song.DislikesCount)
}

// VoteFactor converte o saldo líquido de votos num multiplicador de peso:
// config.VoteWeightStep^(curtidas - descurtidas), limitado a
// [1/config.VoteWeightMaxFactor, config.VoteWeightMaxFactor] para uma
// música muito votada não monopolizar (nem sumir de vez) da rotação.
func VoteFactor(likes, dislikes int) float64 {
	f := math.Pow(config.VoteWeightStep, float64(likes-dislikes))
	return max(1/config.VoteWeightMaxFactor, min(config.VoteWeightMaxFactor, f))
}

// WeightedPickAndRemove sorteia uma música do pool ponderada pelo peso de
// rotação e a remove (mutação in-place, mesma estratégia do código atual).
// Retorna (nil, pool-sem-a-primeira-inativa) se todas as restantes tiverem
// peso zero, para o chamador poder continuar tentando sem loop infinito.
func WeightedPickAndRemove(pool []models.Song) (*models.Song, []models.Song) {
	if len(pool) == 0 {
		return nil, pool
	}

	weights := make([]float64, len(pool))
	var total float64
	for i, song := range pool {
		weights[i] = SongWeight(song)
		total += weights[i]
	}

	if total <= 0 {
		// Todas as músicas restantes são "inativo" (peso 0): descarta uma
		// para evitar loop infinito, quem chama tenta de novo.
		return nil, pool[1:]
	}

	r := rand.Float64() * total
	pickIdx := -1
	for i, w := range weights {
		if w <= 0 {
			continue
		}
		pickIdx = i
		if r < w {
			break
		}
		r -= w
	}
	song := pool[pickIdx]

	next := make([]models.Song, 0, len(pool)-1)
	next = append(next, pool[:pickIdx]...)
	next = append(next, pool[pickIdx+1:]...)

	return &song, next
}

// ApplyVoteShift recalcula o "vote_shift" (quantos degraus de
// config.RotationTiers já foram aplicados por votos) a partir do saldo
// líquido de curtidas/descurtidas e retorna a nova rotação da música e o
// novo vote_shift a persistir.
//
// O deslocamento é incremental a partir da rotação atual (não recalculado
// do zero): cada cruzamento de um múltiplo de config.VoteRotationThreshold
// move a música um degrau, preservando o ajuste manual do admin como ponto
// de partida. O shift devolvido conta só os degraus realmente aplicados: se a
// música já está no limite (ultraleve/ultrapesada), o excedente não é
// contabilizado — senão desfazer uma descurtida numa música ultraleve a
// promoveria a "leve" sem ela nunca ter descido. Músicas "inativo" nunca são tocadas nem promovidas por
// votos — isso é uma desativação manual do admin.
func ApplyVoteShift(currentRotation config.RotationType, currentShift, likes, dislikes int) (newRotation config.RotationType, newShift int) {
	net := likes - dislikes
	desired := net / config.VoteRotationThreshold
	if net < 0 && net%config.VoteRotationThreshold != 0 {
		desired-- // floor division também para negativos
	}

	if currentRotation == config.RotationInativo || currentRotation == "" {
		return currentRotation, desired
	}

	idx := -1
	for i, t := range config.RotationTiers {
		if t == currentRotation {
			idx = i
			break
		}
	}
	if idx == -1 {
		return currentRotation, desired
	}

	newIdx := idx + (desired - currentShift)
	newIdx = max(0, min(len(config.RotationTiers)-1, newIdx))

	return config.RotationTiers[newIdx], currentShift + newIdx - idx
}

// RemoveSameArtist remove do pool qualquer música do mesmo artista que
// `artist` — evita duas músicas do mesmo artista lado a lado dentro do
// mesmo preenchimento de fila (ver comentário equivalente em queue.ts).
func RemoveSameArtist(pool []models.Song, artist string) []models.Song {
	next := pool[:0:0]
	for _, s := range pool {
		if s.Artist != artist {
			next = append(next, s)
		}
	}
	return next
}
