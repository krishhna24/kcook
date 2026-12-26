/* util.c - shared helpers (characterize fixture). */
#include "sqliteInt.h"

int sqlite3Utf8CharLen(const char *zIn, int nByte){
  int r = 0;
  const char *z = zIn;
  while( *z && (nByte<0 || z<zIn+nByte) ){ r++; z++; }
  return r;
}

void sqlite3InsertBuiltinFuncs(FuncDef *aDef, int nDef){
  UNUSED_PARAMETER(aDef);
  UNUSED_PARAMETER(nDef);
}
