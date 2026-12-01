package quickadd

import (
	"strings"
	"testing"
)

func TestMaskText(t *testing.T) {
	cases := map[string]string{
		"makan malam sama Budi jumat jam 7 malam di Sushiro":             "X1 malam sama X2 jumat jam 7 malam di X3",
		"明日15時 田中さんと歯医者":                                                 "明日15時 X1さんとX2",
		"来週月曜 10時から12時 定例会議 渋谷オフィス":                                      "来週月曜 10時から12時 X1 X2X3",
		"12月24日 クリスマスパーティー":                                              "12月24日 X1",
		"3日後 ジム 19時":                                                     "3日後 X1 19時",
		"Lunch w/ john.doe@example.com tomorrow 1pm, call 090-1234-5678": "X1 w/ X2 tomorrow 1pm, X3 X4",
		"Coffee 1530 tomorrow":                                           "X1 1530 tomorrow",
		"Sync 3pm-5pm next fri":                                          "X1 3pm-5pm next fri",
		"Budi and Budi lunch":                                            "X1 and X1 X2", // same word, same placeholder
		"see https://zoom.us/j/123 at 9am":                               "X1 X2 at 9am",
	}
	for in, want := range cases {
		got, mk := maskText(in)
		if got != want {
			t.Errorf("mask(%q)\n got %q\nwant %q", in, got, want)
		}
		if back := mk.restore(got); back != in {
			t.Errorf("restore(%q) = %q, want the input back", got, back)
		}
	}
	// nothing sensitive survives
	sent, _ := maskText("Dinner with 山田太郎 at Sushiro Ginza, budi@x.co 08123456789")
	for _, leak := range []string{"山田", "Sushiro", "Ginza", "budi", "0812"} {
		if strings.Contains(sent, leak) {
			t.Errorf("%q leaked in %q", leak, sent)
		}
	}
}
