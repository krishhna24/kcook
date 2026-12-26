/* Fixture for internal/clangref: shared declarations. */
#define CALL_HELPER(x) helper(x)
#define WRAP(f) f
#define TWICE(x) (CALL_HELPER(x) + CALL_HELPER(x))
typedef struct Thing Thing;
struct Thing {
  int n;
};
typedef void (*cb)(void);
extern int counter;
int shared(int);
