#include "common.h"

static int helper(int x){ return x * 2; }

static void cbB(void){}

int other(int x){
  return helper(x) + shared(x);
}

void reg(void){
  static cb local[] = { cbB };
  local[0]();
}
