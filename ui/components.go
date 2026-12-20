// Package ui is liveview's kit of components: buttons, fields, dialogs,
// menus, tables. Import them in a template by this package and their
// names:
//
//	<script setup>
//	  import { Button, Card, Dialog } from "live/ui"
//	</script>
//
// "live/ui" is short for this package's path,
// github.com/liveforge/laravel-go-liveview/ui. The Laravel package
// imports it, so livelaravel.New in an app's Packages registers its
// components; without Laravel, import it once (a blank import). Their styles
// ship in the npm package of the same version: @import
// "laravel-go-liveview/ui/css" in the app's stylesheet.
package ui
