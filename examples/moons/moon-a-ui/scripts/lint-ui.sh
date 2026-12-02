#!/bin/sh
# Prints only the lint summary, so the model reads a few lines instead of the whole log.
npx --no-install eslint --format compact "${1:-src}" 2>&1 | tail -n 40
