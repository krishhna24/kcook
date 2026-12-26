/* datetool.c - an extension that reuses names from src/ (characterize fixture).
** Nothing here may leak into the context of a src/ function. */
#include "../../src/sqliteInt.h"

typedef long long int i64;
int N = 0;
int Y = 0;

static int isDate(const char *z){
  return z!=0 && z[0]!=0;
}

static void dateFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  UNUSED_PARAMETER(context);
  UNUSED_PARAMETER(argc);
  if( isDate((const char*)sqlite3_value_text(argv[0])) ) N++;
}
