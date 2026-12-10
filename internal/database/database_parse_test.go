package database

import (
	"reflect"
	"testing"
)

func TestParseJSONStringArray(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{`["qwen4-35b-a3b"]`, []string{"qwen4-35b-a3b"}},
		{`["a","b"]`, []string{"a", "b"}},
		{``, []string{}},
		// Legacy comma-separated fallback
		{`a,b`, []string{"a", "b"}},
		{`"qwen4-35b-a3b"`, []string{"qwen4-35b-a3b"}},
	}
	for _, c := range cases {
		got := parseJSONStringArray(c.in)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseJSONStringArray(%q) = %#v, want %#v", c.in, got, c.want)
		}
	}
}

func TestParseJSONIntArray(t *testing.T) {
	cases := []struct {
		in   string
		want []int
	}{
		{`[512,2048,4096]`, []int{512, 2048, 4096}},
		{`[1]`, []int{1}},
		{``, []int{}},
		// Legacy comma-separated fallback
		{`512,2048`, []int{512, 2048}},
	}
	for _, c := range cases {
		got := parseJSONIntArray(c.in)
		if !reflect.DeepEqual(got, c.want) {
			t.Errorf("parseJSONIntArray(%q) = %#v, want %#v", c.in, got, c.want)
		}
	}
}
