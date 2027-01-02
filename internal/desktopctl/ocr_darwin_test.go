package desktopctl

import (
	"reflect"
	"testing"
)

// The script itself was run on a generated picture by hand; this is what it
// printed for one of 800 by 600.
func TestVisionBoxesBecomePicturePixels(t *testing.T) {
	got, err := visionLines([]byte(`[{"text":"Top left button","x":0.0475,"y":0.86667,"w":0.28,"h":0.05667}]`), 800, 600)
	want := []TextLine{{Text: "Top left button", X: 38, Y: 46, Width: 224, Height: 34}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatal(got, err)
	}
}
