#ifndef KCOOK_SQLITE_STUB_H
#define KCOOK_SQLITE_STUB_H

typedef long long sqlite3_int64;
typedef struct sqlite3_context sqlite3_context;
typedef struct sqlite3_value sqlite3_value;

#define SQLITE_NULL 5
#define SQLITE_TRANSIENT ((void(*)(void*))-1)
#define UNUSED_PARAMETER(x) (void)(x)

int sqlite3_value_type(sqlite3_value*);
const unsigned char *sqlite3_value_text(sqlite3_value*);
sqlite3_int64 sqlite3_value_int64(sqlite3_value*);
void sqlite3_result_text(sqlite3_context*, const char*, int, void(*)(void*));
void sqlite3_result_int64(sqlite3_context*, sqlite3_int64);
void sqlite3_result_null(sqlite3_context*);
void *sqlite3_malloc64(unsigned long long);
void sqlite3_free(void*);

#define SQLITE_SKIP_UTF8(zIn) {                        \
  if( (*(zIn++))>=0xc0 ){                              \
    while( (*zIn & 0xc0)==0x80 ){ zIn++; }             \
  }                                                    \
}

typedef struct FuncDef FuncDef;
struct FuncDef {
  signed char nArg;
  unsigned int funcFlags;
  void *pUserData;
  FuncDef *pNext;
  void (*xSFunc)(sqlite3_context*,int,sqlite3_value**);
  void (*xFinalize)(sqlite3_context*);
  void (*xValue)(sqlite3_context*);
  void (*xInverse)(sqlite3_context*,int,sqlite3_value**);
  const char *zName;
};

#define FUNCTION(zName, nArg, iArg, bNC, xFunc) \
  {nArg, 0, (void*)(long)(iArg), 0, xFunc, 0, 0, 0, #zName}
#define WAGGREGATE(zName, nArg, arg, nc, xStep, xFinal, xValue, xInverse, f) \
  {nArg, f, (void*)(long)(arg), 0, xStep, xFinal, xValue, xInverse, #zName}

#endif
