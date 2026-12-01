package app

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type menuBox struct{ x, y, width, height, border, first int }

func (u *ui) menuBounds() menuBox {
	choices := u.choices()
	border := 1
	if u.width < 4 || u.height < 3 {
		border = 0
	}
	width := 0
	for _, choice := range choices {
		width = max(width, ansi.StringWidth(choice)+3+2*border)
	}
	width = min(width, u.width)
	height := min(len(choices)+2*border, u.height)
	return menuBox{
		x: min(u.menuX, u.width-width), y: min(u.menuY, u.height-height),
		width: width, height: height, border: border,
		first: max(0, u.menuIndex-(height-2*border)+1),
	}
}

func (u *ui) drawMenu(lines []string) {
	box := u.menuBounds()
	choices := u.choices()
	for offset := 0; offset < box.height; offset++ {
		var content string
		switch {
		case box.border == 1 && offset == 0:
			content = divider + "┌" + strings.Repeat("─", box.width-2) + "┐"
		case box.border == 1 && offset == box.height-1:
			content = divider + "└" + strings.Repeat("─", box.width-2) + "┘"
		default:
			i := offset - box.border + box.first
			style, marker := title, "  "
			if i == u.menuIndex {
				style, marker = accent, "› "
			}
			width := box.width - 2*box.border
			name := ansi.Truncate(marker+choices[i], width, "…")
			content = style + name + strings.Repeat(" ", width-ansi.StringWidth(name))
			if box.border != 0 {
				content = divider + "│" + content + divider + "│"
			}
		}
		y := box.y + offset
		left := ansi.Cut(lines[y], 0, box.x)
		left += strings.Repeat(" ", max(0, box.x-ansi.StringWidth(left)))
		right := ansi.Cut(lines[y], box.x+box.width, u.width)
		lines[y] = left + reset + content + reset + right
	}
}
