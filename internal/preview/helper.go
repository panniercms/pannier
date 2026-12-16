package preview

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"strings"
)

//go:embed helper.js
var source string

// helper is the script without its comment lines, which are for whoever
// reads the source, not for every page that loads it.
var helper = func() string {
	var b strings.Builder
	for line := range strings.Lines(source) {
		if t := strings.TrimSpace(line); t == "" || strings.HasPrefix(t, "//") {
			continue
		}
		b.WriteString(line)
	}
	return b.String()
}()

// Hash is a short hash of the helper, which changes whenever the script
// does. The script tag Pannier writes into a framed draft view asks for
// v1.js?v=<Hash>, so a browser never runs a copy it cached from an older
// Pannier: v1 is the protocol's version, not the script's, and a script
// cached across an upgrade that added click-to-edit said "ready" but
// ignored the "edit-mode" message.
var Hash = func() string {
	sum := sha256.Sum256([]byte(source))
	return hex.EncodeToString(sum[:6])
}()

// Script is the helper as a classic script (v1.js). Included with
// data-pannier-admin, it connects by itself, in the mode data-pannier-mode
// gives (server by default):
//
//	<script src="https://cms.example.com/admin/preview/v1.js"
//	        data-pannier-admin="https://cms.example.com" data-pannier-mode="server" defer></script>
//
// window.PannierPreview.connect is there for a page that connects itself,
// and window.PannierPreview.attr builds click-to-edit marks.
func Script() []byte {
	return []byte("(function () {\n\"use strict\";\n" + helper + `
var script = document.currentScript;
window.PannierPreview = { connect: connect, attr: attr, version: VERSION };
if (script && script.dataset.pannierAdmin) {
  window.PannierPreview.current = connect({ admin: script.dataset.pannierAdmin, mode: script.dataset.pannierMode });
}
})();
`)
}

// Module is the helper as an ES module (v1.mjs), exporting connect and
// attr:
//
//	import { connect } from "https://cms.example.com/admin/preview/v1.mjs";
//	const preview = connect({ admin: "https://cms.example.com", mode: "client", expand: ["author"] });
//	preview.onUpdate((record) => render(record));
func Module() []byte {
	return []byte(helper + "\nexport { connect, attr, VERSION as version };\n")
}
