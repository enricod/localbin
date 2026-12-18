package exif

import (
	"testing"
	"time"
)

func TestParseJSON(t *testing.T) {
	data := []byte(`[
	 {"SourceFile":"a.jpg","DateTimeOriginal":"2023-05-01 12:34:56","FileModifyDate":"2024-01-01 00:00:00"},
	 {"SourceFile":"b.orf","DateTimeOriginal":"0000:00:00 00:00:00","CreateDate":"2022-02-03 04:05:06"},
	 {"SourceFile":"c.png","FileModifyDate":"2021-12-31 23:59:59"},
	 {"SourceFile":"d.png"}
	]`)
	got, err := ParseJSON(data)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]Date{
		"a.jpg": {time.Date(2023, 5, 1, 12, 34, 56, 0, time.UTC), "DateTimeOriginal"},
		"b.orf": {time.Date(2022, 2, 3, 4, 5, 6, 0, time.UTC), "CreateDate"},
		"c.png": {time.Date(2021, 12, 31, 23, 59, 59, 0, time.UTC), "FileModifyDate"},
	}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k, w := range want {
		if g := got[k]; !g.Time.Equal(w.Time) || g.Tag != w.Tag {
			t.Errorf("%s: got %v, want %v", k, g, w)
		}
	}
}
