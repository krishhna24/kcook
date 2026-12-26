#include "common.h"

static int helper(int x){ return x + 1; }

int counter = 0;

int shared(int x){
  return CALL_HELPER(x) + counter + TWICE(x);
}

static void cbA(void){}

static const cb table[] = { WRAP(cbA), 0 };

int useThing(Thing *t){
  return t->n + (int)sizeof(struct Thing) + (table[0] != 0);
}

#if 0
int dead(void){ return helper(1); }
#endif
