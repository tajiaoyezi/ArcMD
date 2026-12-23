package app

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Ciao1019/ArcMD/internal/pdfdoc"
)

func TestMathArrayAndSymbolsRenderAndExport(t *testing.T) {
	a, tt := newTestApp(t)
	const source = `# Array and symbols

Inline norm: $\|x\|_2=\sqrt{\sum_{i=1}^{n}|x_i|^2}$.

$$
\left|x\right|,\quad \left\|x\right\|
$$

$$
\|x\|_2=\sqrt{\sum_{i=1}^{n}|x_i|^2}
$$

$$
\begin{array}{c|c|c}
x & y & z\\
\hline
1 & 2 & 3\\
4 & 5 & 6
\end{array}
$$

$$
\left[
\begin{array}{|*{2}{r:c@{}}l|ccc|}
\hline
a_1 & a_2 & a_3 & a_4 & a_5 & a_6 & a_7 & a_8\\
b_1 & b_2 & b_3 & b_4 & b_5 & b_6 & b_7 & b_8\\
\hdashline
c_1 & c_2 & c_3 & c_4 & \frac{M}{N} & c_6 & c_7 & c_8\\
d_1 & d_2 & d_3 & d_4 & d_5 & d_6 & d_7 & d_8 & d_9\\
\hline
\end{array}
\right]
$$

Fallback: $\begin{array}{p{2em}} q & r \end{array}$.

$$
\emptyset \qquad \varnothing
$$
`
	if err := writeNative(root(a), "Array.arcmd", source); err != nil {
		t.Fatal(err)
	}
	a.open("Array.arcmd")
	t.Run("Snapshot", func(t *testing.T) {
		dir := snapshotDir(t, "set ARCMD_SNAPSHOT to render arrays and symbols")
		tt.Frame()
		savePNG(t, filepath.Join(dir, "math-array-and-symbols.png"), tt)

		tt.Resize(365, 760)
		tt.SetScale(2)
		tt.Frame()
		tt.Advance(450 * time.Millisecond)
		tt.Frame()
		savePNG(t, filepath.Join(dir, "math-array-narrow-2x.png"), tt)
		tt.SetScale(1)
		tt.Resize(1200, 760)
	})

	a.exportPDF()
	finishTestPDF(t, a, tt)
	// The system's PDF reader orders the text of formulas differently from one
	// macOS version to the next, so the text is read without it.
	data, err := os.ReadFile(filepath.Join(root(a), "Array.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := pdfdoc.OpenBytesPureGo(data)
	if err != nil {
		t.Fatal(err)
	}
	defer doc.Close()
	text := strings.Join(strings.Fields(doc.PageText(0)), "")
	for _, bar := range []string{"∣", "∥"} {
		if n := strings.Count(text, bar); n != 6 {
			t.Errorf("PDF text %q contains %d %s glyphs, want 6", text, n, bar)
		}
	}
	if strings.ContainsAny(text, "|‖") {
		t.Errorf("PDF contains non-math bars: %q", text)
	}
	for _, want := range []string{"∣x∣", "∥x∥", "xyz123456", "qr", "∅∅"} {
		if !strings.Contains(text, want) {
			t.Errorf("PDF text %q does not contain %q", text, want)
		}
	}

	// PDF extractors can group a wide array by columns rather than rows.
	for row, cols := range []int{8, 8, 8, 9} {
		for col := 1; col <= cols; col++ {
			if row == 2 && col == 5 {
				continue // The fraction replaces c5.
			}
			cell := fmt.Sprintf("%c%d", 'a'+row, col)
			if n := strings.Count(text, cell); n != 1 {
				t.Errorf("PDF text %q contains %d copies of cell %q, want 1", text, n, cell)
			}
		}
	}
	for _, glyph := range []string{"M", "N"} {
		if n := strings.Count(text, glyph); n != 1 {
			t.Errorf("PDF text %q contains %d copies of fraction glyph %q, want 1", text, n, glyph)
		}
	}
}
