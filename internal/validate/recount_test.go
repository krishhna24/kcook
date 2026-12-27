package validate

import "testing"

func TestRecount(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{
			"wrong counts",
			"--- a/f.c\n+++ b/f.c\n@@ -1,6 +1,9 @@ ctx\n a\n+b\n c\n",
			"--- a/f.c\n+++ b/f.c\n@@ -1,2 +1,3 @@ ctx\n a\n+b\n c\n",
		},
		{
			"blank context lines and trailing blanks",
			"--- a/f.c\n+++ b/f.c\n@@ -3 +3 @@\n a\n\n-b\n+c\n\n\n",
			"--- a/f.c\n+++ b/f.c\n@@ -3,3 +3,3 @@\n a\n \n-b\n+c\n",
		},
		{
			"two files",
			"--- a/f.c\n+++ b/f.c\n@@ -1,9 +1,9 @@\n-x\n+y\n--- a/g.c\n+++ b/g.c\n@@ -5,1 +5,1 @@\n+z\n",
			"--- a/f.c\n+++ b/f.c\n@@ -1,1 +1,1 @@\n-x\n+y\n--- a/g.c\n+++ b/g.c\n@@ -5,0 +5,1 @@\n+z\n",
		},
		{
			"prose after the diff",
			"--- a/f.c\n+++ b/f.c\n@@ -1,5 +1,5 @@\n a\n+b\nNote:\n- this explains it\n",
			"--- a/f.c\n+++ b/f.c\n@@ -1,1 +1,2 @@\n a\n+b\nNote:\n- this explains it\n",
		},
		{
			"no newline marker",
			"--- a/f.c\n+++ b/f.c\n@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+b\n",
			"--- a/f.c\n+++ b/f.c\n@@ -1,1 +1,1 @@\n-a\n\\ No newline at end of file\n+b\n",
		},
		{
			"correct diff unchanged",
			"--- a/f.c\n+++ b/f.c\n@@ -1,3 +1,3 @@\n a\n-b\n+c\n d\n",
			"--- a/f.c\n+++ b/f.c\n@@ -1,3 +1,3 @@\n a\n-b\n+c\n d\n",
		},
	}
	for _, c := range cases {
		if got := string(Recount([]byte(c.in))); got != c.want {
			t.Errorf("%s:\n got %q\nwant %q", c.name, got, c.want)
		}
	}
}
