#include "stub/sqlite_stub.h"

static void kcookOneFunc(sqlite3_context *context, int argc, sqlite3_value **argv){
  UNUSED_PARAMETER(argc);
  UNUSED_PARAMETER(argv);
  sqlite3_result_int64(context, 1)
}

FuncDef aKcookFunc[] = {
  FUNCTION(kcook_one,        0, 0, 0, kcookOneFunc     ),
};
