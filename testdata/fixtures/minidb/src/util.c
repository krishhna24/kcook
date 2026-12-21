/* util.c - shared helpers. */
#include "minidb.h"

/* Same name as the static helper in func.c: calls from func.c must
** resolve to func.c's copy, calls from util.c to this one. */
static int helper(int x){
  return x * 2;
}

unsigned int strHash(const char *z){
  unsigned int h = 0;
  while( *z ){ h = (h<<3) ^ h ^ (unsigned char)*z++; }
  return h + helper(1);
}

void minidbInsertBuiltinFuncs(FuncDef *aDef, int nDef){
  (void)aDef; (void)nDef;
}
