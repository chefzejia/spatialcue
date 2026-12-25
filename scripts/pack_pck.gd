extends SceneTree

func _init() -> void:
	var src_dir := ""
	var prefix := ""
	var out_pck := ""
	for arg in OS.get_cmdline_user_args():
		if arg.begins_with("--src="):
			src_dir = arg.substr(6)
		elif arg.begins_with("--prefix="):
			prefix = arg.substr(9).trim_suffix("/")
		elif arg.begins_with("--out="):
			out_pck = arg.substr(6)
	if src_dir == "" or prefix == "" or out_pck == "":
		push_error("usage: pack_pck.gd -- --src=<dir> --prefix=res://cartridges/<exp>/<rel> --out=<out.pck>")
		quit(1)
		return

	var packer := PCKPacker.new()
	var err := packer.pck_start(out_pck)
	if err != OK:
		push_error("pck_start failed: %d" % err)
		quit(1)
		return

	var count := _add_dir(packer, src_dir, prefix)
	if count == 0:
		push_error("no files found in " + src_dir)
		quit(1)
		return

	err = packer.flush(false)
	if err != OK:
		push_error("pck flush failed: %d" % err)
		quit(1)
		return

	print("packed %d files into %s under %s" % [count, out_pck, prefix])
	quit(0)

func _add_dir(packer: PCKPacker, disk_dir: String, res_prefix: String) -> int:
	var da := DirAccess.open(disk_dir)
	if da == null:
		push_error("cannot open directory: " + disk_dir)
		return 0
	var added := 0
	da.list_dir_begin()
	var name := da.get_next()
	while name != "":
		if name != "." and name != "..":
			var full_disk := disk_dir.path_join(name)
			var full_res := res_prefix + "/" + name
			if da.current_is_dir():
				added += _add_dir(packer, full_disk, full_res)
			else:
				var err := packer.add_file(full_res, full_disk)
				if err != OK:
					push_error("add_file failed for %s: %d" % [full_disk, err])
					return 0
				added += 1
		name = da.get_next()
	da.list_dir_end()
	return added
