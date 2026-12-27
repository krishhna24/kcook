#include "stub/sqlite_stub.h"

static void kcookLenFunc(sqlite3_context *context, sqlite3_value *pVal){
  sqlite3_result_int64(context, sqlite3_value_int64(pVal));
}

FuncDef aKcookFunc[] = {
  FUNCTION(kcook_len,        1, 0, 0, kcookLenFunc     ),
};
