package main

import (
	"github.com/egoist/mygo/ui"
	d "github.com/num-scope/deskfold/internal/desktop"
)

var (
	shield  = d.Glyph("M12 2l8 3v6c0 5-3.5 8.5-8 11-4.5-2.5-8-6-8-11V5zM8.5 11.5l2.5 2.5 4.5-5")
	history = d.Glyph("M3 10a9 9 0 1 1 2 8M3 4v6h6M12 7v5l3 2")
	more    = ui.MustParseSVG([]byte(`<svg width="24" height="24" xmlns="http://www.w3.org/2000/svg">
		<circle cx="4" cy="12" r="1.8"/><circle cx="12" cy="12" r="1.8"/><circle cx="20" cy="12" r="1.8"/>
	</svg>`))
	workspaceArt = ui.MustParseSVG([]byte(`<svg width="220" height="140" viewBox="0 0 220 140" xmlns="http://www.w3.org/2000/svg">
	<defs>
		<linearGradient id="folder" x1="0%" y1="0%" x2="25%" y2="100%"><stop stop-color="#8998FF"/><stop offset="1" stop-color="#555CD0"/></linearGradient>
		<linearGradient id="paper" x1="0%" y1="0%" x2="0%" y2="100%"><stop stop-color="#FFFFFF"/><stop offset="1" stop-color="#EBEFFF"/></linearGradient>
	</defs>
	<ellipse cx="110" cy="120" rx="83" ry="7" fill="#EEF0FC"/>
	<path d="M40 58c0-6 4-10 10-10h29l12 10h73c6 0 10 4 10 10v43c0 5-4 9-10 9H50c-6 0-10-4-10-10Z" fill="#4955BD"/>
	<g transform="rotate(-12 91 63)">
		<rect x="44" y="30" width="83" height="70" rx="7" fill="#FFEAAD" stroke="#EDC577" stroke-width="1.5"/>
		<path d="M55 43h22M55 50h44M55 57h26" fill="none" stroke="#D4A356" stroke-linecap="round" stroke-width="3"/>
	</g>
	<g transform="rotate(5 130 56)">
		<rect x="82" y="17" width="94" height="78" rx="9" fill="url(#paper)" stroke="#ABB6EE" stroke-width="1.5"/>
		<path d="M82 34h94" stroke="#D0D7F5" stroke-width="1.5"/>
		<circle cx="92" cy="26" r="2" fill="#7D8AEB"/><circle cx="99" cy="26" r="2" fill="#ABB6F8"/><circle cx="106" cy="26" r="2" fill="#CED5FF"/>
		<rect x="91" y="42" width="23" height="35" rx="4" fill="#DFE5FC"/>
		<rect x="121" y="42" width="45" height="13" rx="4" fill="#929FEB"/>
		<rect x="121" y="60" width="45" height="18" rx="4" fill="#CAD4F9"/>
	</g>
	<path d="M38 72c-.8-5.5 2-9 8-9h36c5 0 7 1 11 5l4 4h76c6 0 9 4 8 9l-6 31c-1 5-5 8-10 8H54c-5 0-9-3-10-8Z" fill="url(#folder)" stroke="#5A67D3" stroke-width="1.5"/>
	<path d="M43 66h39c3 0 5 1 8 4l5 5h80" fill="none" stroke="#A7B0FF" stroke-width="1.6" stroke-linecap="round"/>
	<path d="M94 93h28m-25 6h22" fill="none" stroke="#E4E8FF" stroke-width="3.4" stroke-linecap="round"/>
	<path d="M24 66v10m-5-5h10m166-33v13m-6-6.5h12" fill="none" stroke="#ACB8F6" stroke-width="2" stroke-linecap="round"/>
	<circle cx="38" cy="26" r="3.5" fill="#CED5FF"/><circle cx="197" cy="95" r="3" fill="#F7CD7C"/>
</svg>`))
)
