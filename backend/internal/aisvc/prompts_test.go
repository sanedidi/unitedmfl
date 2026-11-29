package aisvc

import (
	"image"
	"image/color"
	"image/draw"
	"strings"
	"testing"
)

func TestKitPrompts(t *testing.T) {
	k := KitSettings{Scope: "body"} // saved before 29.11
	k.merge()
	if k.Scope != "anatomy" || k.Prompts.Player != DefaultKitPrompts.Player || k.Prompts.Etalon == "" {
		t.Fatalf("merge: scope %q, prompts filled %v", k.Scope, k.Prompts.Player != "")
	}
	k.Prompts.Etalon = "Make a jersey of {team_name}." // lost {element_instructions}
	k.Prompts.PlayerMulti = "Use the person: {admin_person_description}"
	e := map[string]string{}
	k.validate(e)
	if e["kit.prompts.etalon"] == "" || e["kit.prompts.player_multi"] != "" {
		t.Fatalf("validation: %v", e)
	}
	// an edited prompt is the one sent
	k.Prompts.Etalon = "Custom {team_name}: {element_instructions}"
	p := etalonPrompt(EtalonInput{Team: "NAVBAHOR", Elements: []EtalonElement{{ID: 1, Kind: "sponsor", Text: "…ICK", Place: "chest_middle"}}}, keyByName("green"), map[int]int{}, k.Prompts)
	if !strings.HasPrefix(p, "Custom NAVBAHOR: Element 1:\nSponsor logo.\nPosition: across the middle of the chest.") || strings.Contains(p, "ICK") {
		t.Fatalf("custom prompt: %q", p)
	}
}

func TestArmPlaceholders(t *testing.T) {
	const w, h = 600, 800
	green := color.RGBA{0x08, 0xF0, 0x10, 0xFF}
	master, jersey := fakeMaster(w, h, green, true)
	if _, alpha, z, _, err := buildPlate(master, keyByName("green")); err != nil || hasArms(alpha, z) {
		t.Fatalf("a master without arms: err=%v arms=%v", err, hasArms(alpha, z))
	}
	// bare arms below the sleeves, in the key colour
	for _, r := range []image.Rectangle{image.Rect(8, h*66/100, jersey.Min.X-3, h), image.Rect(jersey.Max.X+3, h*66/100, w-8, h)} {
		draw.Draw(master, r, &image.Uniform{green}, image.Point{}, draw.Src)
	}
	plate, alpha, z, _, err := buildPlate(master, keyByName("green"))
	if err != nil {
		t.Fatal(err)
	}
	if !hasArms(alpha, z) {
		t.Fatal("arm placeholders not found")
	}
	arm := image.Pt(jersey.Min.X/2+4, h*85/100)
	if alpha.GrayAt(arm.X, arm.Y).Y != 255 || plate.RGBAAt(arm.X, arm.Y) == green {
		t.Fatalf("arm: alpha %d, plate %v", alpha.GrayAt(arm.X, arm.Y).Y, plate.RGBAAt(arm.X, arm.Y))
	}
	for y := jersey.Min.Y + h*3/100 + 6; y < h; y += 3 {
		for x := jersey.Min.X; x < jersey.Max.X; x += 3 {
			if alpha.GrayAt(x, y).Y != 0 {
				t.Fatalf("jersey pixel %d,%d editable", x, y)
			}
		}
	}
}
