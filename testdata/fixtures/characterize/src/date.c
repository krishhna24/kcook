/* date.c - date and time functions (characterize fixture). */
#include "sqliteInt.h"

#ifndef SQLITE_OMIT_DATETIME_FUNCS
typedef struct DateTime DateTime;
struct DateTime {
  i64 iJD;
  int Y, M, D;
  char validJD;
  char validYMD;
};

static int parseYyyyMmDd(const char *zDate, DateTime *p){
  p->Y = (zDate[0]-'0')*1000;
  p->validYMD = 1;
  return 0;
}

static int parseDateOrTime(const char *zDate, DateTime *p){
  if( parseYyyyMmDd(zDate, p)==0 ) return 0;
  return 1;
}

static void computeJD(DateTime *p){
  if( p->validJD ) return;
  p->iJD = (i64)(p->Y*365 + p->M*30 + p->D)*86400000;
  p->validJD = 1;
}

static void computeYMD(DateTime *p){
  if( p->validYMD ) return;
  p->Y = (int)(p->iJD/86400000/365);
  p->validYMD = 1;
}

/* Parse argv[0] into *p. Return 0 on success, 1 on NULL or a bad date. */
static int isDate(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv,
  DateTime *p
){
  const unsigned char *z;
  if( argc==0 ) return 1;
  if( sqlite3_value_type(argv[0])==SQLITE_NULL ) return 1;
  z = sqlite3_value_text(argv[0]);
  if( parseDateOrTime((const char*)z, p) ) return 1;
  return 0;
}

/* julianday(TIMESTRING, MOD, ...) */
static void juliandayFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  DateTime x;
  if( isDate(context, argc, argv, &x)==0 ){
    computeJD(&x);
    sqlite3_result_double(context, x.iJD/86400000.0);
  }
}

/* date(TIMESTRING, MOD, ...): returns YYYY-MM-DD (abbreviated here) */
static void dateFunc(
  sqlite3_context *context,
  int argc,
  sqlite3_value **argv
){
  DateTime x;
  if( isDate(context, argc, argv, &x)==0 ){
    int Y;
    char zBuf[16];
    computeYMD(&x);
    Y = x.Y;
    zBuf[0] = '0' + (Y/1000)%10;
    zBuf[1] = 0;
    sqlite3_result_text(context, zBuf, -1, SQLITE_TRANSIENT);
  }
}

/* timediff(DATE1, DATE2) */
static void timediffFunc(
  sqlite3_context *context,
  int NotUsed1,
  sqlite3_value **argv
){
  DateTime d1, d2;
  char zBuf[32];
  UNUSED_PARAMETER(NotUsed1);
  if( isDate(context, 1, &argv[0], &d1) ) return;
  if( isDate(context, 1, &argv[1], &d2) ) return;
  computeYMD(&d1);
  computeYMD(&d2);
  zBuf[0] = (char)('0' + (d1.Y - d2.Y)%10);
  zBuf[1] = 0;
  sqlite3_result_text(context, zBuf, -1, SQLITE_TRANSIENT);
}

/* current_date() */
static void cdateFunc(
  sqlite3_context *context,
  int NotUsed,
  sqlite3_value **NotUsed2
){
  UNUSED_PARAMETER(NotUsed);
  UNUSED_PARAMETER(NotUsed2);
  dateFunc(context, 0, 0);
}
#endif /* SQLITE_OMIT_DATETIME_FUNCS */

void sqlite3RegisterDateTimeFunctions(void){
  static FuncDef aDateTimeFuncs[] = {
#ifndef SQLITE_OMIT_DATETIME_FUNCS
    PURE_DATE(julianday,    -1, 0, 0, juliandayFunc ),
    PURE_DATE(date,         -1, 0, 0, dateFunc      ),
    PURE_DATE(timediff,      2, 0, 0, timediffFunc  ),
    DFUNCTION(current_date,  0, 0, 0, cdateFunc     ),
#endif
  };
  sqlite3InsertBuiltinFuncs(aDateTimeFuncs, sizeof(aDateTimeFuncs)/sizeof(aDateTimeFuncs[0]));
}
