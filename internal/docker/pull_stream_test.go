package docker

import (
	"bytes"
	"strings"
	"testing"
)

func TestReadBuildStreamPullProgress(t *testing.T) {
	input := strings.Join([]string{
		`{"id":"1645cfdb7f22","status":"Pulling fs layer"}`,
		`{"id":"881fc932939e","status":"Already exists","progressDetail":{}}`,
		`{"id":"1645cfdb7f22","status":"Downloading","progressDetail":{"current":2209792,"total":67108864},"progress":"[====>       ]  2.209MB/67.11MB"}`,
		`{"id":"1645cfdb7f22","status":"Downloading","progressDetail":{"current":2209792,"total":67108864}}`,
		`{"id":"1645cfdb7f22","status":"Downloading","progressDetail":{"current":67108864,"total":67108864}}`,
		`{"id":"1645cfdb7f22","status":"Download complete","progressDetail":{}}`,
		`{"id":"1645cfdb7f22","status":"Extracting","progressDetail":{"current":116,"total":116}}`,
		`{"id":"1645cfdb7f22","status":"Pull complete","progressDetail":{}}`,
		`{"stream":"Step 1/2 : FROM postgres:18-alpine\n"}`,
		`{"aux":{"ID":"sha256:abc"}}`,
	}, "\n") + "\n"

	var sink bytes.Buffer
	result, err := readBuildStream(strings.NewReader(input), &sink)
	if err != nil {
		t.Fatal(err)
	}
	if result.ImageID != "sha256:abc" {
		t.Fatalf("image id = %q, want sha256:abc", result.ImageID)
	}
	out := sink.String()
	for _, want := range []string{
		"1645cfdb7f22 Pulling fs layer\n",
		"881fc932939e Already exists 0B\n",
		"1645cfdb7f22 Downloading 2.21MB\n",
		"1645cfdb7f22 Downloading 67.11MB\n",
		"1645cfdb7f22 Download complete 0B\n",
		"1645cfdb7f22 Extracting 116B\n",
		"1645cfdb7f22 Pull complete 0B\n",
		"Step 1/2 : FROM postgres:18-alpine\n",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output missing %q\n---\n%s", want, out)
		}
	}
	// The duplicated Downloading frame is de-duplicated.
	if strings.Count(out, "Downloading 2.21MB") != 1 {
		t.Errorf("duplicate progress lines not filtered:\n%s", out)
	}
}

func TestHumanBytes(t *testing.T) {
	cases := map[int64]string{
		0:          "0B",
		116:        "116B",
		999:        "999B",
		1000:       "1kB",
		901100:     "901.1kB",
		2209792:    "2.21MB",
		67108864:   "67.11MB",
		1073741824: "1.074GB",
	}
	for input, want := range cases {
		if got := humanBytes(input); got != want {
			t.Errorf("humanBytes(%d) = %q, want %q", input, got, want)
		}
	}
}

func TestReadBuildStreamError(t *testing.T) {
	input := "{\"errorDetail\":{\"message\":\"manifest unknown\"}}\n"
	var sink bytes.Buffer
	_, err := readBuildStream(strings.NewReader(input), &sink)
	if err == nil || !strings.Contains(err.Error(), "manifest unknown") {
		t.Fatalf("err = %v, want manifest unknown", err)
	}
}
