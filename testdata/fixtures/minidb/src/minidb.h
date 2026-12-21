/* minidb.h - a tiny SQLite-shaped header used as a test fixture for kcook. */
#ifndef MINIDB_H
#define MINIDB_H

typedef struct sqlite3_context sqlite3_context;
typedef struct sqlite3_value sqlite3_value;

typedef struct FuncDef FuncDef;
struct FuncDef {
  int nArg;
  unsigned int funcFlags;
  void *pUserData;
  void (*xSFunc)(sqlite3_context*, int, sqlite3_value**);
  void (*xFinalize)(sqlite3_context*);
  const char *zName;
};

#define SQLITE_NULL 5
#define MINIDB_FUNC_CONSTANT 0x0800

#define FUNCTION(zName, nArg, iArg, bNC, xFunc) \
  {nArg, MINIDB_FUNC_CONSTANT, (void*)(iArg), xFunc, 0, #zName}
#define PURE_DATE(zName, nArg, iArg, bNC, xFunc) \
  {nArg, MINIDB_FUNC_CONSTANT, (void*)(iArg), xFunc, 0, #zName}
#define WAGGREGATE(zName, nArg, arg, nc, xStep, xFinal, xValue, xInverse, f) \
  {nArg, (f), (void*)(arg), xStep, xFinal, #zName}

int sqlite3_value_type(sqlite3_value*);
const unsigned char *sqlite3_value_text(sqlite3_value*);
int sqlite3_value_bytes(sqlite3_value*);
double sqlite3_value_double(sqlite3_value*);
void sqlite3_result_int(sqlite3_context*, int);
void sqlite3_result_double(sqlite3_context*, double);
void sqlite3_result_text(sqlite3_context*, const char*, int, void(*)(void*));
void *sqlite3_aggregate_context(sqlite3_context*, int);

unsigned int strHash(const char *z);
void minidbInsertBuiltinFuncs(FuncDef *aDef, int nDef);
void minidbRegisterBuiltinFunctions(void);
void minidbRegisterDateFunctions(void);

#endif /* MINIDB_H */
