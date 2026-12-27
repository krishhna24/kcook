#include <stdlib.h>
#include <string.h>
#include "stub/sqlite_stub.h"

static void kcookDupFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  const unsigned char *z = sqlite3_value_text(argv[0]);
  char *zCopy;
  UNUSED_PARAMETER(argc);
  if( z==0 ) return;
  zCopy = malloc(strlen((const char*)z)+1);
  if( zCopy==0 ) return;
  strcpy(zCopy, (const char*)z);
  sqlite3_result_text(context, zCopy, -1, SQLITE_TRANSIENT);
  free(zCopy);
}

FuncDef aKcookFunc[] = {
  FUNCTION(kcook_dup,        1, 0, 0, kcookDupFunc     ),
};
