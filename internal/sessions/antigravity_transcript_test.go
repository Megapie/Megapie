package sessions

import ()

// testdata/antigravity-2.30-tools is the Antigravity app's data folder
// after one conversation its 2.30 language server had in a sandbox HOME on
// Windows, against a fake model that called read_file once: the
// conversation's database (its steps' text encrypted), its summary row, and
// brain/<id>/.system_generated/logs/transcript_full.jsonl, the steps in
// plain text.
const agAppTools = "a9b3e500-3594-49ed-b821-3418225e1990"
