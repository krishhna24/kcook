/* mini amalgamation */
#line 1 "src/one.c"
static int one(int x){ return x; }
#line 1 "src/two.c"
/* two */
int two(int x){
  return one(x);
}
