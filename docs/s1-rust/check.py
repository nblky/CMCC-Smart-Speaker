#!/usr/bin/env python3
# SPDX-License-Identifier: GPL-2.0-only
"""Host-only checks for S1 requirements, acceptance cases and OpenAPI examples."""
import json
from pathlib import Path
import re

from jsonschema import Draft202012Validator
from openapi_spec_validator import validate

DOCS = Path(__file__).resolve().parent


def check_traceability():
    def rows(name, pattern):
        text = (DOCS / name).read_text(encoding='utf-8')
        found = {}
        for key, row in re.findall(rf'^\| ({pattern}) \| (.*)$', text, re.MULTILINE):
            if key in found:
                raise ValueError(f'{name}: duplicate ID {key}')
            found[key] = row
        if not found:
            raise ValueError(f'{name}: no IDs found')
        return found

    requirements = rows('requirements.md', r'S1-\d+')
    cases = rows('verification.md', r'T\d+')
    linked = set()
    for key, row in requirements.items():
        ids = set(re.findall(r'T\d+', row.rstrip(' |').rsplit('|', 1)[-1]))
        if not ids or ids - cases.keys():
            raise ValueError(f'{key}: missing or invalid acceptance references {sorted(ids)}')
        linked.update(ids)
    if unlinked := cases.keys() - linked:
        raise ValueError(f'Unlinked acceptance cases: {sorted(unlinked)}')
    print(f'Checked {len(requirements)} requirements and {len(cases)} linked acceptance cases')


def examples(node):
    if isinstance(node, dict):
        if 'schema' in node and 'example' in node:
            yield node['schema'], node['example']
        for value in node.values():
            yield from examples(value)
    elif isinstance(node, list):
        for value in node:
            yield from examples(value)


def main():
    check_traceability()
    spec = json.loads((DOCS / 'openapi.json').read_text(encoding='utf-8'))
    validate(spec)
    validator = Draft202012Validator(spec)
    count = 0
    for schema, example in examples(spec):
        validator.evolve(schema=schema).validate(example)
        count += 1
    if count == 0:
        raise ValueError('No request or response examples found')
    print(f'Validated OpenAPI {spec["openapi"]} and {count} examples')


if __name__ == '__main__':
    main()
