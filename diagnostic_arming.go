package main
import("github.com/egoist/mygo/ui";"github.com/egoist/mygo/naturalobs")
func diagnosticArmShortcut(c *ui.Context,host,source int64){
 if naturalobs.Enabled() && c.Shortcut(ui.Ctrl|ui.Alt,ui.KeyF9) && !c.ShortcutRepeated(){naturalobs.Arm(host,source)}
}
