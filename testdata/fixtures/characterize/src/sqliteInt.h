/* sqliteInt.h - a small SQLite-shaped header (characterize fixture). */
#ifndef SQLITEINT_H
#define SQLITEINT_H

typedef long long int i64;
typedef struct sqlite3_context sqlite3_context;
typedef struct sqlite3_value sqlite3_value;
typedef struct FuncDef FuncDef;
struct FuncDef {
  int nArg;
  void (*xSFunc)(sqlite3_context*, int, sqlite3_value**);
  const char *zName;
};

#define SQLITE_NULL 5
#define SQLITE_BLOB 4
#define SQLITE_TRANSIENT ((void(*)(void*))-1)
#define UNUSED_PARAMETER(x) (void)(x)

#define FUNCTION(zName, nArg, iArg, bNC, xFunc) {nArg, xFunc, #zName}
#define PURE_DATE(zName, nArg, iArg, bNC, xFunc) {nArg, xFunc, #zName}
#define DFUNCTION(zName, nArg, iArg, bNC, xFunc) {nArg, xFunc, #zName}
#define WAGGREGATE(zName, nArg, arg, nc, xStep, xFinal, xValue, xInverse, f) {nArg, xStep, #zName}

int sqlite3_value_type(sqlite3_value*);
int sqlite3_value_bytes(sqlite3_value*);
int sqlite3_value_int(sqlite3_value*);
double sqlite3_value_double(sqlite3_value*);
const unsigned char *sqlite3_value_text(sqlite3_value*);
const void *sqlite3_value_blob(sqlite3_value*);
sqlite3_value *sqlite3_value_dup(const sqlite3_value*);
void sqlite3_value_free(sqlite3_value*);
void sqlite3_result_int(sqlite3_context*, int);
void sqlite3_result_double(sqlite3_context*, double);
void sqlite3_result_text(sqlite3_context*, const char*, int, void(*)(void*));
void sqlite3_result_error_nomem(sqlite3_context*);
void *sqlite3_aggregate_context(sqlite3_context*, int);
int sqlite3Utf8CharLen(const char *z, int nByte);
void sqlite3InsertBuiltinFuncs(FuncDef *aDef, int nDef);

#endif /* SQLITEINT_H */
