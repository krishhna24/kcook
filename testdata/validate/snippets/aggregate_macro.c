#include "stub/sqlite_stub.h"

typedef struct KcookSum { sqlite3_int64 n; } KcookSum;
static KcookSum g;

static void kcookSumStep(sqlite3_context *context, int argc, sqlite3_value **argv){
  UNUSED_PARAMETER(context);
  UNUSED_PARAMETER(argc);
  g.n += sqlite3_value_int64(argv[0]);
}
static void kcookSumFinal(sqlite3_context *context){
  sqlite3_result_int64(context, g.n);
}

FuncDef aKcookFunc[] = {
  AGGREGATE(kcook_sum,       1, 0, 0, kcookSumStep, kcookSumFinal),
};
