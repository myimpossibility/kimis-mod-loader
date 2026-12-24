package main

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestImportAndLayout(t *testing.T) {
	d := t.TempDir()
	e := &Engine{data: d}
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range []string{"mapArt Luy/Brawlhaven/Platform_BH4A.png", "mapArt Luy/Brawlhaven/Platform_BH4B.png",
		"mapArt Luy/Backgrounds/BG_Brawlhaven.jpg", "mapArt Luy/Brawlhaven/Thumbs.db", "mapArt Luy/loose.png"} {
		w, _ := zw.Create(n)
		w.Write([]byte("x"))
	}
	zw.Close()
	zr, _ := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	pk, err := e.ImportMapPack(zr, "Luy's Map Mod Pack")
	if err != nil {
		t.Fatal(err)
	}
	if pk.Name != "Luy's Map Mod Pack" {
		t.Fatal(pk.Name)
	}
	for _, want := range []string{"Brawlhaven/Platform_BH4A.png", "Brawlhaven/Platform_BH4B.png", "Backgrounds/BG_Brawlhaven.jpg"} {
		if _, err := os.Stat(filepath.Join(e.packDir(pk.ID), want)); err != nil {
			t.Fatal("missing", want)
		}
	}
	// .db dropped, loose single-segment dropped
	if _, err := os.Stat(filepath.Join(e.packDir(pk.ID), "Brawlhaven", "Thumbs.db")); err == nil {
		t.Fatal(".db kept")
	}
	if e.packArt(pk.ID, "Brawlhaven", "BG_Brawlhaven.jpg") == "" {
		t.Fatal("bg not found via packArt")
	}
	if e.packArt(pk.ID, "Brawlhaven", "Platform_BH4A.png") == "" {
		t.Fatal("plat not found via packArt")
	}
}

func TestParseLayout(t *testing.T) {
	x := []byte(`<LevelDesc AssetDir="X" LevelName="X"><CameraBounds X="-100" Y="-50" W="2000" H="1000"/>` +
		`<Background AssetName="BG_X.jpg" W="2048" H="1151"/>` +
		`<MovingPlatform X="500" Y="300"><Platform Scale="2" X="10" Y="0"><Asset AssetName="Float.png" W="100" H="50"/></Platform></MovingPlatform>` +
		`<Platform X="0" Y="0"><Asset AssetName="Main.png" W="-200" H="100" X="50"/></Platform>` +
		`<Platform Theme="Christmas"><Asset AssetName="Snow.png" W="10" H="10"/></Platform></LevelDesc>`)
	lay, ok := parseLayout(x)
	if !ok {
		t.Fatal("not ok")
	}
	if lay.Cam != [4]float64{-100, -50, 2000, 1000} || lay.BG != "BG_X.jpg" {
		t.Fatal(lay.Cam, lay.BG)
	}
	if len(lay.Pieces) != 2 {
		t.Fatalf("want 2 pieces (holiday skipped), got %d: %+v", len(lay.Pieces), lay.Pieces)
	}
	// Float: MovingPlatform(500,300)+Platform scale2,x10 -> asset at world x=500+10*1=510, w=100*2=200
	f := lay.Pieces[0]
	if f.File != "Float.png" || f.X != 510 || f.W != 200 || f.Y != 300 {
		t.Fatalf("float wrong: %+v", f)
	}
	// Main: negative W=-200 at X=50 -> spans [50-200,50]=[-150,50], flipX true
	m := lay.Pieces[1]
	if m.File != "Main.png" || !m.FlipX || m.X != -150 || m.W != 200 {
		t.Fatalf("main wrong: %+v", m)
	}
}
