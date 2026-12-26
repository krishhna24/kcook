package characterize

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func set(names ...string) map[string]bool {
	m := map[string]bool{}
	for _, n := range names {
		m[n] = true
	}
	return m
}

func TestSkeletonDocExample(t *testing.T) {
	src := `static void f(sqlite3_context *ctx, int argc, sqlite3_value **argv){
  DateTime x;
  if( isDate(ctx, argc, argv, &x)==0 ){
    computeJD(&x);
  }
}`
	got, err := NormalizeBody(src, set("DateTime", "isDate", "computeJD"))
	notImplemented(t, err, "M2 task 2.7 (NormalizeBody)")
	want := []string{
		"DateTime _ ;",
		"if ( isDate ( _ , _ , _ , & _ ) == # ) {",
		"computeJD ( & _ ) ;",
		"}",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NormalizeBody:\n got %q\nwant %q", got, want)
	}
}

func TestSkeletonTokens(t *testing.T) {
	src := `int g(int n) /* header { ignored */
{
  // a comment with a } brace
  const char *z = "}{;"; char c = '}';
  int i;
#ifdef SQLITE_DEBUG
  debugOnly(n);
#endif
  for(i=0; i<n; i++){ n -= 0x1fULL; }
  if( n<=-1.5e+3 && p->x ){ return n<<=2; }else{ goto oom; }
  do{ i--; }while( i>0 )
  ;
oom:
  return sqlite3_strlen(z) + c;
}`
	got, err := NormalizeBody(src, set("sqlite3_strlen"))
	notImplemented(t, err, "M2 task 2.7 (NormalizeBody)")
	want := []string{
		"const char * _ = # ;",
		"char _ = # ;",
		"int _ ;",
		"_ ( _ ) ;",
		"for ( _ = # ; _ < _ ; _ ++ ) {",
		"_ -= # ;",
		"}",
		"if ( _ <= - # && _ -> _ ) {",
		"return _ <<= # ;",
		"}",
		"else {",
		"goto _ ;",
		"}",
		"do {",
		"_ -- ;",
		"}",
		"while ( _ > # ) ;",
		"_ : return sqlite3_strlen ( _ ) + _ ;",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("NormalizeBody:\n got %s\nwant %s", strings.Join(got, "\n     "), strings.Join(want, "\n     "))
	}
	if _, err := NormalizeBody("int x;", nil); err == nil || errors.Is(err, ErrNotImplemented) {
		t.Errorf("no body: want a real error, got %v", err)
	}
}

func TestTemplatePair(t *testing.T) {
	a := Skeleton{Callback: "aFunc", Lines: []string{"x ;", "A ;", "B ;", "y ;", "C ;", "}"}}
	b := Skeleton{Callback: "bFunc", Lines: []string{"A ;", "q ;", "r ;", "B ;", "C ;", "}"}}
	got := MineTemplates([]Skeleton{b, a}, TemplateOptions{})
	want := []Template{{
		Lines:        []string{Hole, "A ;", Hole, "B ;", Hole, "C ;", "}"},
		Support:      []string{"aFunc", "bFunc"},
		ContentLines: 3,
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("pair:\n got %+v\nwant %+v", got, want)
	}

	got = MineTemplates([]Skeleton{
		{Callback: "x", Lines: []string{"P ;", "Q ;"}},
		{Callback: "y", Lines: []string{"Q ;", "P ;"}},
	}, TemplateOptions{MinContentLines: 1})
	if len(got) != 1 || !reflect.DeepEqual(got[0].Lines, []string{Hole, "Q ;", Hole}) {
		t.Errorf("tie-break: got %+v, want lines [%s Q ; %s]", got, Hole, Hole)
	}

	got = MineTemplates([]Skeleton{
		{Callback: "x", Lines: []string{"a ;", "}"}},
		{Callback: "y", Lines: []string{"b ;", "}"}},
	}, TemplateOptions{})
	if got == nil || len(got) != 0 {
		t.Errorf("want an empty non-nil slice, got %#v", got)
	}
}

func TestTemplateMergeAndRank(t *testing.T) {
	common := []string{"S1 ;", "S2 ;"}
	skels := []Skeleton{
		{Callback: "a", Lines: append([]string{"a ;"}, common...)},
		{Callback: "b", Lines: append([]string{"b ;"}, common...)},
		{Callback: "c", Lines: append(append([]string{}, common...), "T1 ;", "T2 ;", "T3 ;")},
		{Callback: "d", Lines: []string{"T1 ;", "T2 ;", "T3 ;"}},
		{Callback: "e", Lines: []string{"U1 ;", "U2 ;"}},
		{Callback: "f", Lines: []string{"U1 ;", "U2 ;"}},
	}
	got := MineTemplates(skels, TemplateOptions{TopK: 10})
	want := []Template{
		{Lines: []string{Hole, "S1 ;", "S2 ;", Hole}, Support: []string{"a", "b", "c"}, ContentLines: 2},
		{Lines: []string{Hole, "T1 ;", "T2 ;", "T3 ;"}, Support: []string{"c", "d"}, ContentLines: 3},
		{Lines: []string{Hole, "S1 ;", "S2 ;"}, Support: []string{"a", "b"}, ContentLines: 2},
		{Lines: []string{"U1 ;", "U2 ;"}, Support: []string{"e", "f"}, ContentLines: 2},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("merge and rank:\n got %+v\nwant %+v", got, want)
	}
	got = MineTemplates(skels, TemplateOptions{})
	if len(got) != DefaultTopK {
		t.Errorf("default TopK: got %d templates, want %d", len(got), DefaultTopK)
	}
}

func TestTemplateYearweek(t *testing.T) {
	f := loadFixture(t)
	skels, err := Skeletons(f.ix, f.src, relatedFor(t, f, yearweekScores, yearweekRelated...))
	notImplemented(t, err, "M2 tasks 2.3 (ScopeEdge) and 2.7 (NormalizeBody)")
	byName := map[string][]string{}
	for _, s := range skels {
		byName[s.Callback] = s.Lines
	}
	wantDate := []string{
		"DateTime _ ;",
		"if ( isDate ( _ , _ , _ , & _ ) == # ) {",
		"int _ ;",
		"char _ [ # ] ;",
		"computeYMD ( & _ ) ;",
		"_ = _ . _ ;",
		"_ [ # ] = # + ( _ / # ) % # ;",
		"_ [ # ] = # ;",
		"sqlite3_result_text ( _ , _ , - # , SQLITE_TRANSIENT ) ;",
		"}",
	}
	if !reflect.DeepEqual(byName["dateFunc"], wantDate) {
		t.Errorf("dateFunc skeleton:\n got %s\nwant %s", strings.Join(byName["dateFunc"], "\n     "), strings.Join(wantDate, "\n     "))
	}

	got := MineTemplates(skels, TemplateOptions{})
	want := []Template{
		{
			Lines: []string{
				Hole, "char _ [ # ] ;", Hole, "computeYMD ( & _ ) ;", Hole, "_ [ # ] = # ;",
				"sqlite3_result_text ( _ , _ , - # , SQLITE_TRANSIENT ) ;", Hole,
			},
			Support: []string{"dateFunc", "timediffFunc"}, ContentLines: 4,
		},
		{
			Lines:   []string{"DateTime _ ;", "if ( isDate ( _ , _ , _ , & _ ) == # ) {", Hole, "}"},
			Support: []string{"dateFunc", "juliandayFunc"}, ContentLines: 2,
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("yearweek templates:\n got %+v\nwant %+v", got, want)
	}
}
