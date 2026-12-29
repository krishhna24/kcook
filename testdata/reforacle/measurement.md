# Reference oracle measurement

Reference: duckdb v2.0.1. SQLite under test: 3.55.0 (the correct, unmasked build).

Comparable cases: 201 of 229. Disagreements before allowlisting: 18 (9.0%). Unexplained after allowlisting: 0 (0.0%).

Naive baseline (statement run unchanged on the reference, no mapping, no allowlist): 130 of 229 cases disagree (56.8%), 108 of them because the reference rejected the statement.

| function | cases | agree | disagree (allowlisted) | disagree (unexplained) | not comparable | error |
|---|---|---|---|---|---|---|
| abs | 6 | 6 | 0 | 0 | 0 | 0 |
| char | 8 | 6 | 2 | 0 | 0 | 0 |
| concat | 7 | 7 | 0 | 0 | 0 | 0 |
| count | 5 | 5 | 0 | 0 | 0 | 0 |
| group_concat | 11 | 8 | 0 | 0 | 3 | 0 |
| hex | 5 | 4 | 1 | 0 | 0 | 0 |
| instr | 10 | 6 | 0 | 0 | 4 | 0 |
| json_array_length | 7 | 7 | 0 | 0 | 0 | 0 |
| json_extract | 12 | 11 | 0 | 0 | 1 | 0 |
| json_group_array | 5 | 3 | 1 | 0 | 1 | 0 |
| json_group_object | 5 | 3 | 1 | 0 | 1 | 0 |
| json_object | 7 | 7 | 0 | 0 | 0 | 0 |
| json_patch | 6 | 6 | 0 | 0 | 0 | 0 |
| json_quote | 7 | 6 | 1 | 0 | 0 | 0 |
| json_type | 7 | 7 | 0 | 0 | 0 | 0 |
| julianday | 6 | 4 | 0 | 0 | 2 | 0 |
| log | 8 | 6 | 2 | 0 | 0 | 0 |
| min | 7 | 6 | 1 | 0 | 0 | 0 |
| octet_length | 6 | 6 | 0 | 0 | 0 | 0 |
| replace | 7 | 7 | 0 | 0 | 0 | 0 |
| round | 10 | 9 | 1 | 0 | 0 | 0 |
| sign | 6 | 5 | 0 | 0 | 1 | 0 |
| strftime | 8 | 5 | 0 | 0 | 3 | 0 |
| substr | 11 | 8 | 2 | 0 | 1 | 0 |
| sum | 12 | 10 | 2 | 0 | 0 | 0 |
| timediff | 10 | 0 | 0 | 0 | 10 | 0 |
| trim | 7 | 7 | 0 | 0 | 0 | 0 |
| unhex | 7 | 5 | 2 | 0 | 0 | 0 |
| unicode | 5 | 4 | 1 | 0 | 0 | 0 |
| unixepoch | 6 | 5 | 0 | 0 | 1 | 0 |
| upper | 5 | 4 | 1 | 0 | 0 | 0 |
| TOTAL | 229 | 183 | 18 | 0 | 28 | 0 |

## Allowlisted disagreements

- hex: `SELECT hex(NULL)`. SQLite `''`, reference `NULL`. [hex-null] SQLite hex(NULL) returns the empty string (NULL is treated as an empty blob); DuckDB hex(NULL) is NULL.
- upper: `SELECT upper('é')`. SQLite `'é'`, reference `'É'`. [upper-ascii-only] SQLite's built-in upper() only folds ASCII letters (no ICU); DuckDB applies full Unicode case mapping ('é' -> 'É').
- round: `SELECT round(1.5e-30, 31)`. SQLite `1.0e-30`, reference `1.9999999999999998e-30`. [round-30-digits] At 30 digits the engines' last bit differs: SQLite rounds through its printf (round(1.5e-30, 30) is 1.0e-30, since the double 1.5e-30 is just below the half), DuckDB multiplies by 10^30 (2e-30, and 1.2e-30 gives 9.999999999999999e-31).
- unicode: `SELECT unicode('')`. SQLite `NULL`, reference `-1`. [unicode-empty] SQLite unicode('') is NULL; DuckDB unicode('') is -1.
- char: `SELECT char(65, NULL, 66)`. SQLite `'A'`, reference `'AB'`. [char-null-arg] SQLite char() treats a NULL argument as code point 0 and emits U+0000 (quote() then stops at the NUL); DuckDB chr(NULL) is NULL and concat() skips it.
- char: `SELECT hex(char(column1)) FROM (VALUES (-1),(1114112),(55296))`. SQLite `'EFBFBD', 'EFBFBD', 'EDA080'`, reference `error:Invalid Input Error: Invalid UTF8 Codepoint -1`. [char-out-of-range] SQLite char() replaces a code point below 0 or above U+10FFFF with U+FFFD (src/func.c charFunc); DuckDB chr() raises an error.
- unhex: `SELECT unhex('4')`. SQLite `NULL`, reference `X'04'`. [unhex-odd-length] SQLite unhex() returns NULL for an odd number of hex digits; DuckDB left-pads with a 0 nibble (unhex('abc') = x'0ABC').
- unhex: `SELECT unhex('zz')`. SQLite `NULL`, reference `error:Invalid Input Error: Invalid input for hex digit: z`. [unhex-invalid-digit] SQLite unhex() returns NULL for a non-hex character; DuckDB raises 'Invalid input for hex digit'.
- min: `SELECT min(1, NULL, 2)`. SQLite `NULL`, reference `1`. [min-scalar-null] SQLite's multi-argument min() returns NULL if any argument is NULL; DuckDB least() skips NULLs.
- log: `SELECT ln(-1)`. SQLite `NULL`, reference `NaN`. [ln-domain] SQLite math functions return NULL for domain errors (ln(0), ln(-1)); DuckDB 2.x returns -inf/nan and DuckDB 1.x raises 'cannot take logarithm'.
- log: `SELECT ln(0)`. SQLite `NULL`, reference `-Inf`. [ln-domain] SQLite math functions return NULL for domain errors (ln(0), ln(-1)); DuckDB 2.x returns -inf/nan and DuckDB 1.x raises 'cannot take logarithm'.
- json_quote: `SELECT json_quote(NULL)`. SQLite `'null'`, reference `NULL`. [json-quote-null] SQLite json_quote(NULL) returns the JSON text 'null'; DuckDB json_quote(NULL) is SQL NULL.
- json_group_array: `SELECT json_group_array(column1) FROM (VALUES (1)) WHERE 0`. SQLite `'[]'`, reference `NULL`. [json-group-array-empty] Over no rows SQLite json_group_array() returns '[]'; DuckDB returns NULL.
- substr: `SELECT hex(substr(CAST(x'80808041' AS TEXT), 2))`. SQLite `'41'`, reference `'7838305C7838305C78383041'`. [substr-invalid-utf8] SQLite keeps the bytes of a BLOB cast to TEXT as they are, invalid UTF-8 included, and substr() counts characters over them by lead bytes; DuckDB renders non-ASCII bytes of a BLOB cast to VARCHAR as \\xNN escapes.
- substr: `SELECT hex(substr(CAST(x'808041' AS TEXT), 1, 1))`. SQLite `'8080'`, reference `'5C'`. [substr-invalid-utf8] SQLite keeps the bytes of a BLOB cast to TEXT as they are, invalid UTF-8 included, and substr() counts characters over them by lead bytes; DuckDB renders non-ASCII bytes of a BLOB cast to VARCHAR as \\xNN escapes.
- sum: `SELECT sum(column1) FROM (VALUES (9223372036854775807),(1))`. SQLite `error:integer overflow`, reference `9223372036854775808`. [sum-integer-overflow] SQLite sum() raises 'integer overflow' when the int64 accumulator overflows; DuckDB sums integers into a 128-bit HUGEINT and returns the exact value.
- sum: `SELECT sum(column2) OVER (ORDER BY column1 GROUPS BETWEEN 1 PRECEDING AND CURRENT ROW) FROM (VALUES (1,20),(2,-9223372036854775808),(2,-10),(3,-10),(4,0),(5,9223372036854775807))`. SQLite `error:integer overflow`, reference `20, -9223372036854775798, -9223372036854775798, -9223372036854775828, -10, 9223372036854775807`. [sum-integer-overflow] SQLite sum() raises 'integer overflow' when the int64 accumulator overflows; DuckDB sums integers into a 128-bit HUGEINT and returns the exact value.
- json_group_object: `SELECT json_group_object(column1, column2) FROM (VALUES ('a',1)) WHERE 0`. SQLite `'{}'`, reference `NULL`. [json-group-object-empty] Over no rows SQLite json_group_object() returns '{}'; DuckDB returns NULL.

## Not comparable

- sign: `SELECT sign(x'01')`: sign: SQLite sign() of a blob is NULL; DuckDB has no sign(BLOB) and no blob to number cast (notes, sign row)
- unixepoch: `SELECT unixepoch('2024-01-01', '+1 day')`: unixepoch: SQLite's date/time modifiers, numeric (Julian day) time values and non-ISO time strings have no DuckDB equivalent (notes Q3)
- julianday: `SELECT julianday('2024-03-01', '-1 day')`: julianday: SQLite's date/time modifiers, numeric (Julian day) time values and non-ISO time strings have no DuckDB equivalent (notes Q3)
- julianday: `SELECT julianday(0)`: julianday: SQLite's date/time modifiers, numeric (Julian day) time values and non-ISO time strings have no DuckDB equivalent (notes Q3)
- instr: `SELECT instr(x'0102030405', x'0304')`: instr: SQLite instr() on blobs counts bytes; DuckDB has no instr(BLOB, BLOB) (notes, instr row)
- instr: `SELECT instr(x'00808001', x'01')`: instr: SQLite instr() on blobs counts bytes; DuckDB has no instr(BLOB, BLOB) (notes, instr row)
- instr: `SELECT instr(x'616263', 'b')`: instr: SQLite instr() on blobs counts bytes; DuckDB has no instr(BLOB, BLOB) (notes, instr row)
- instr: `SELECT instr('abc', x'616263')`: instr: SQLite instr() on blobs counts bytes; DuckDB has no instr(BLOB, BLOB) (notes, instr row)
- json_group_array: `SELECT json_group_array(column1) FROM (VALUES (1),('a'),(NULL),(2.5))`: VALUES column 1 mixes storage classes (number, text); a reference column has one static type
- substr: `SELECT substr(x'0102030405', 2, 2)`: substr: SQLite substr() on a blob counts bytes; DuckDB 2.x has no substr(BLOB) and DuckDB 1.x reads the literal as text (notes, substr row)
- group_concat: `SELECT group_concat(column1, column2) FROM (VALUES ('a', NULL),('b', '+'),('c', '*'))`: group_concat: SQLite applies each row's own separator when it is a column; DuckDB requires a constant separator
- group_concat: `SELECT group_concat(column2, column3) OVER (ORDER BY column1 ROWS BETWEEN 2 PRECEDING AND CURRENT ROW) FROM (VALUES (1,'a','-'),(2,'b','-'),(3,'c','==='),(4,'d','-'),(5,'e','-'))`: group_concat: SQLite applies each row's own separator when it is a column; DuckDB requires a constant separator
- group_concat: `SELECT group_concat(column2, column3) OVER (ORDER BY column1 ROWS BETWEEN 1 FOLLOWING AND 2 FOLLOWING) FROM (VALUES (1,'a','-'),(2,'b','=='),(3,'c','-'),(4,'d','=='))`: group_concat: SQLite applies each row's own separator when it is a column; DuckDB requires a constant separator
- strftime: `SELECT strftime('%s', '2024-01-01 00:00:00')`: strftime: SQLite strftime specifier %s has no reference equivalent
- strftime: `SELECT strftime('%%x %Q', '2024-01-01')`: strftime: SQLite strftime specifier %Q has no reference equivalent
- strftime: `SELECT strftime('%I %p %e|%k|%l', '2024-01-01 15:04:00')`: strftime: SQLite strftime specifier %e has no reference equivalent
- timediff: `SELECT timediff('2024-03-01', '2024-02-28')`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff('2023-02-28', '2024-02-29')`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff('2024-01-01 12:00:00', '2024-01-01 11:59:59.5')`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff('2025-01-01', '2024-01-01')`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff('2024-01-01', 'x')`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff(NULL, '2024-01-01')`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff(column1, column2) FROM (VALUES ('2024-01-31','2024-01-31'),('2024-01-31','2023-02-28'),('2024-01-31','0001-01-01'))`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff(column1, column2) FROM (VALUES ('2024-02-29','2024-01-31'),('2024-01-31','2023-12-31 10:00'))`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff(column1, column2) FROM (VALUES ('2024-01-31','2024-02-29'),('2024-01-31','2024-03-31'))`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- timediff: `SELECT timediff(column1, column2) FROM (VALUES ('2024-02-29','2025-01-01'),('2024-01-31','2025-01-01'),('2024-12-31','2025-01-01'))`: timediff: DuckDB has no timediff(); SQLite's '(+|-)YYYY-MM-DD HH:MM:SS.SSS' calendar description has no DuckDB equivalent (age() borrows months differently) (notes, timediff row).
- json_extract: `SELECT column1 -> column2 FROM (VALUES ('[10,20,30,[40,50]]', -1),('[10,20,30,[40,50]]', '[0]'),('{"a":1}', '[0]'))`: VALUES column 2 mixes storage classes (number, text); a reference column has one static type
- json_group_object: `SELECT json_group_object(column1, column2) FROM (VALUES ('a',1),('b','x'),('c',NULL))`: VALUES column 2 mixes storage classes (number, text); a reference column has one static type

## Agreements that needed normalization

- abs: `SELECT abs(-9223372036854775808)` (both raised an error)
- round: `SELECT round(42)` (integer/real)
- json_array_length: `SELECT json_array_length('[1,')` (both raised an error)
- json_type: `SELECT json_type('{"a":1', '$')` (both raised an error)
- json_patch: `SELECT json_patch('{"a":1', '{}')` (both raised an error)
- sum: `SELECT sum(column1) FROM (VALUES (0.1),(0.2),(0.3))` (float tolerance)
- sum: `SELECT avg(column1) FROM (VALUES (0.1),(0.2),(0.3))` (float tolerance)
- json_extract: `SELECT json_extract('{"a":{"b":[1,2,3]}}', '$.a.b[1]')` (json)
- json_extract: `SELECT json_extract('[1,2,3]', '$[#-1]')` (json)
- json_extract: `SELECT json_extract('{"a":', '$')` (both raised an error)
- json_object: `SELECT json_object('a')` (both raised an error)
- json_object: `SELECT json_object(1, 2)` (both raised an error)
