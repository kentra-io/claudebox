#!/bin/bash
FILE_PATH=$(jq -r '.tool_input.file_path // empty')
if [[ "$FILE_PATH" == *.go ]]; then
  cd "$CLAUDE_PROJECT_DIR" && make test 2>&1
  if [ $? -ne 0 ]; then
    echo "Tests failed after editing $FILE_PATH. Fix the implementation, not the tests." >&2
    exit 2
  fi
fi
exit 0
