package tree

import (
	"slices"
	"strings"
	"testing"
)

func count(lines []string, chars string) int {
	n := 0
	for _, l := range lines {
		for _, r := range l {
			if strings.ContainsRune(chars, r) {
				n++
			}
		}
	}
	return n
}

func TestPlantSeed(t *testing.T) {
	for _, c := range [][2]int{{0, 0}, {0, 1}, {0, 7}, {-1, 3}, {5, 0}} {
		got := Plant(c[0], c[1])
		if len(got) != 1 || strings.TrimSpace(got[0]) != "o" {
			t.Errorf("Plant(%d, %d) = %q, want a seed", c[0], c[1], got)
		}
	}
}

func TestPlantDeterministic(t *testing.T) {
	for total := 0; total <= 12; total++ {
		for done := 0; done <= total; done++ {
			if a, b := Plant(done, total), Plant(done, total); !slices.Equal(a, b) {
				t.Fatalf("Plant(%d, %d) differs between calls:\n%s\n---\n%s", done, total, strings.Join(a, "\n"), strings.Join(b, "\n"))
			}
		}
	}
}

func TestPlantFits(t *testing.T) {
	for total := 0; total <= 30; total++ {
		for done := 0; done <= total; done++ {
			lines := Plant(done, total)
			if len(lines) == 0 || len(lines) > 16 {
				t.Errorf("Plant(%d, %d) has %d rows", done, total, len(lines))
			}
			for _, l := range lines {
				if len([]rune(l)) > Width || l != strings.TrimRight(l, " ") {
					t.Errorf("Plant(%d, %d) line %q too wide or not trimmed", done, total, l)
				}
			}
			if last := lines[len(lines)-1]; !strings.ContainsAny(last, "|o") {
				t.Errorf("Plant(%d, %d) doesn't stand on the ground: %q", done, total, last)
			}
		}
	}
}

func TestPlantGrowsWithDone(t *testing.T) {
	for total := 1; total <= 12; total++ {
		prev := Plant(0, total)
		for done := 1; done <= total; done++ {
			cur := Plant(done, total)
			if count(cur, "&") <= count(prev, "&") {
				t.Errorf("Plant(%d, %d) has %d leaves, not more than %d at done-1", done, total, count(cur, "&"), count(prev, "&"))
			}
			if len(cur) < len(prev) {
				t.Errorf("Plant(%d, %d) is shorter than at done-1", done, total)
			}
			if count(cur, `\/`) < count(prev, `\/`)-2 {
				t.Errorf("Plant(%d, %d) lost branches", done, total)
			}
			prev = cur
		}
	}
	if count(Plant(1, 10), `\/`) >= count(Plant(10, 10), `\/`) {
		t.Error("a finished tree should branch more than a sapling")
	}
}

func TestPlantSizesWithTotal(t *testing.T) {
	prev := Plant(1, 1)
	for total := 2; total <= 12; total++ {
		cur := Plant(total, total)
		if len(cur) < len(prev) || count(cur, "&") < count(prev, "&") {
			t.Errorf("full tree for %d topics is smaller than for %d", total, total-1)
		}
		prev = cur
	}
	if small, big := Plant(2, 2), Plant(10, 10); len(small) >= len(big) || count(small, "&") >= count(big, "&") {
		t.Error("10 topics should grow a bigger tree than 2")
	}
	if !slices.Equal(Plant(8, 8), Plant(12, 12)) {
		t.Error("size should stop growing at 8 topics")
	}
}

func TestRuns(t *testing.T) {
	got := Runs(" &&\\|/ o")
	want := []Run{{"", " "}, {"leaf", "&&"}, {"wood", `\|/`}, {"", " "}, {"seed", "o"}}
	if !slices.Equal(got, want) {
		t.Errorf("Runs = %q, want %q", got, want)
	}
	if Runs("") != nil {
		t.Error("empty line should have no runs")
	}
}
