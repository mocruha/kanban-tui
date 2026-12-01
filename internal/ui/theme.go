package ui

import (
	"github.com/charmbracelet/lipgloss"
	"github.com/lucasb-eyer/go-colorful"
)

// Hierarquia visual (teoria de design de TUI):
//   - posição + peso + cor, nesta ordem;
//   - o foco tem um cue NÃO-cor (borda grossa + "▸"), que sobrevive a
//     NO_COLOR e a terminais de 16 cores;
//   - gradiente SEQUENCIAL (mesma matiz, luminância decrescente ao longo do
//     fluxo) codifica progressão A Fazer → Feito; não é arco-íris categórico;
//   - concluído = tachado + dim (o dim cobre terminais sem strikethrough).

// brandColor é a cor do título do app (independe das lanes do quadro).
var brandColor = lipgloss.Color("#457b9d")

// columnRamp devolve n cores da mesma matiz, clara no início do fluxo e
// escura no fim (azul #8ecae6 → #1d3557, interpolada em Lab para
// luminância perceptualmente suave). n=1 → só a cor clara.
func columnRamp(n int) []lipgloss.Color {
	lo := mustHex("#8ecae6") // A Fazer: claro
	hi := mustHex("#1d3557") // fim do fluxo: escuro/saturado
	out := make([]lipgloss.Color, n)
	for i := range out {
		t := 0.0
		if n > 1 {
			t = float64(i) / float64(n-1)
		}
		out[i] = lipgloss.Color(lo.BlendLab(hi, t).Hex())
	}
	return out
}

func mustHex(s string) colorful.Color {
	c, err := colorful.Hex(s)
	if err != nil {
		panic(err) // literais do pacote: falha aqui é bug de digitação
	}
	return c
}

// laneStyle desenha a moldura de uma lane: RoundedBorder (fina) para lanes
// inativas, ThickBorder para a lane focada — o cue de foco que independe de
// cor. A cor vem do ramp da coluna.
func (m Model) laneStyle(i int, active bool) lipgloss.Style {
	border := lipgloss.RoundedBorder()
	if active {
		border = lipgloss.ThickBorder()
	}
	return lipgloss.NewStyle().
		Border(border).
		BorderForeground(m.laneColor(i)).
		Padding(0, 1)
}

func (m Model) laneColor(i int) lipgloss.Color {
	if len(m.ramp) == 0 {
		return brandColor
	}
	return m.ramp[min(i, len(m.ramp)-1)]
}
