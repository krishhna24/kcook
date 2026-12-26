Fixture for internal/characterize (M2). Not C; ignored by the scanner.

A small SQLite-shaped tree: two FuncDef tables (aBuiltinFunc in src/func.c,
aDateTimeFuncs in src/date.c), shared helpers, and an extension file
(ext/misc/datetool.c) that deliberately reuses names from src/:

  - static dateFunc / isDate      -> same-named statics across files (M1 limitation 3)
  - globals N and Y               -> M1 resolves the locals N (instrFunc) and Y (dateFunc)
                                     to these, because it does not filter locals (limitation 2)
  - typedef i64                   -> M1 picks this copy over src/sqliteInt.h ("ext/" < "src/"),
                                     because it has no translation-unit scoping (limitation 1)

The index for this tree is written by hand in internal/characterize/fixture_test.go
(index.NewFromParts), including those M1 mistakes, so M2 can be built before M1.
If you edit a file here, update the line numbers there; TestFixtureSanity checks them.
