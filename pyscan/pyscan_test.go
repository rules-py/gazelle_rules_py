package pyscan

import (
	"reflect"
	"testing"
)

func TestScanClassifiesImportsByWhereTheyRun(t *testing.T) {
	src := `"""Docs mentioning import fake."""
from __future__ import annotations
import os, sys as system
from typing import TYPE_CHECKING
from .sibling import (
    a,  # comment
    b as c,
)
from analytics.features import \
    embedding
s = "import not_an_import"

if TYPE_CHECKING:
    from api.models import User
    def helper():
        import inside_typing
else:
    import fallback

class Handler:
    import class_level

    def run(self):
        from libs.core import heavy
        if True: import nested
        if typing.TYPE_CHECKING: import deferred_type

async def fetch():
    import aiohttp
x = 1; import after_semicolon
`
	want := []Import{
		{Kind: TopLevel, Module: "__future__", Name: "annotations"},
		{Kind: TopLevel, Module: "os"},
		{Kind: TopLevel, Module: "sys"},
		{Kind: TopLevel, Module: "typing", Name: "TYPE_CHECKING"},
		{Kind: TopLevel, Module: "sibling", Name: "a", Level: 1},
		{Kind: TopLevel, Module: "sibling", Name: "b", Level: 1},
		{Kind: TopLevel, Module: "analytics.features", Name: "embedding"},
		{Kind: TypeOnly, Module: "api.models", Name: "User"},
		{Kind: TypeOnly, Module: "inside_typing"},
		{Kind: TopLevel, Module: "fallback"},
		{Kind: TopLevel, Module: "class_level"},
		{Kind: Deferred, Module: "libs.core", Name: "heavy"},
		{Kind: Deferred, Module: "nested"},
		{Kind: TypeOnly, Module: "deferred_type"},
		{Kind: Deferred, Module: "aiohttp"},
		{Kind: TopLevel, Module: "after_semicolon"},
	}
	if got := Scan([]byte(src)); !reflect.DeepEqual(got, want) {
		t.Errorf("Scan() =\n%v\nwant\n%v", got, want)
	}
}

func TestScanReadsPytestPluginsAsImports(t *testing.T) {
	src := `pytest_plugins = (
    'tools.pytest.collection',
    "tools.pytest.mocks",
)
x = "tools.not_a_plugin"

def f():
    pytest_plugins = ["ignored.inside"]
`
	want := []Import{
		{Kind: TopLevel, Module: "tools.pytest.collection"},
		{Kind: TopLevel, Module: "tools.pytest.mocks"},
		{Kind: StringRef, Module: "tools.not_a_plugin"},
		{Kind: StringRef, Module: "ignored.inside"},
	}
	if got := Scan([]byte(src)); !reflect.DeepEqual(got, want) {
		t.Errorf("Scan() = %+v, want %+v", got, want)
	}
}

func TestScanReadsPatchTargetsAndDottedStrings(t *testing.T) {
	src := `config = {
    'extensions': [
        'pkg.rendering.template.i18n',
    ],
    'host': 'api.example.com',
    'plain': 'nodots',
    'path': "a/b.c",
    'version': "1.2.3",
}

def test_x():
    mock.patch('core.logic.account_service.deactivate', return_value=None).start()
    patch("pkg.mod.func")
    mocker.patch.object(obj, "attr")
    name = "inside.function.string"
`
	want := []Import{
		{Kind: StringRef, Module: "extensions"},
		{Kind: StringRef, Module: "pkg.rendering.template.i18n"},
		{Kind: StringRef, Module: "host"},
		{Kind: StringRef, Module: "api.example.com"},
		{Kind: StringRef, Module: "plain"},
		{Kind: StringRef, Module: "nodots"},
		{Kind: StringRef, Module: "path"},
		{Kind: StringRef, Module: "version"},
		{Kind: StringRef, Module: "core.logic.account_service.deactivate", Patched: true},
		{Kind: StringRef, Module: "pkg.mod.func", Patched: true},
		{Kind: StringRef, Module: "attr"},
		{Kind: StringRef, Module: "inside.function.string"},
	}
	if got := Scan([]byte(src)); !reflect.DeepEqual(got, want) {
		t.Errorf("Scan() = %+v, want %+v", got, want)
	}
}

func TestDataRefsNeedFileAndKeepDataExtensions(t *testing.T) {
	src := []byte(`import os
current_dir = os.path.dirname(os.path.abspath(__file__))
path = os.path.join(current_dir, 'control.json')
other = "./public_suffix_list.dat"
code = "module.py"
`)
	want := []string{"control.json", "./public_suffix_list.dat"}
	if got := DataRefs(src); !reflect.DeepEqual(got, want) {
		t.Errorf("DataRefs() = %v, want %v", got, want)
	}
	if got := DataRefs([]byte(`x = "control.json"`)); got != nil {
		t.Errorf("DataRefs() without __file__ = %v, want nil", got)
	}
}
