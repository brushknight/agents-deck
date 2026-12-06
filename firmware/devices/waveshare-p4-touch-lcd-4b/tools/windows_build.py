"""Run IDF's long linker-generator argument list without Windows cmd.exe.

pioarduino invokes ldgen through SCons' command shell. A P4 framework rebuild
exceeds cmd.exe's 8191-character limit in ordinary checkout paths. Keep the
original arguments in the build directory and run ldgen in its IDF Python.
"""
import json
import os
from pathlib import Path
import subprocess
import sys

import platformio

Import("env")  # noqa: F821 (SCons)

if os.name == "nt":
    original_spawn = env["SPAWN"]  # noqa: F821

    def spawn(sh, escape, cmd, args, process_env):
        argv = [str(arg).strip('"') for arg in args]
        if argv and Path(argv[0]).name.lower() == "pio.exe":
            # A uv-installed pio launcher may be copied without its companion
            # script by the framework builder. Invoke its Python module instead.
            core_python = Path(platformio.__file__).resolve().parents[3] / "Scripts" / "python.exe"
            python = str(core_python) if core_python.is_file() else sys.executable
            return subprocess.call([python, "-m", "platformio", *argv[1:]], env=process_env)
        if len(argv) > 1 and Path(argv[1]).name == "ldgen.py":
            build = Path(env.subst("$BUILD_DIR"))  # noqa: F821
            arguments = build / "ldgen-arguments.json"
            wrapper = build / "ldgen-windows.py"
            arguments.write_text(json.dumps(argv[1:]), encoding="utf-8")
            wrapper.write_text(
                "import json, runpy, sys\n"
                "from pathlib import Path\n"
                "sys.argv = json.loads(Path(sys.argv[1]).read_text(encoding='utf-8'))\n"
                "sys.path.insert(0, str(Path(sys.argv[0]).parent))\n"
                "runpy.run_path(sys.argv[0], run_name='__main__')\n",
                encoding="utf-8",
            )
            return subprocess.call([argv[0], str(wrapper), str(arguments)], env=process_env)
        return original_spawn(sh, escape, cmd, args, process_env)

    env.Replace(SPAWN=spawn)  # noqa: F821
