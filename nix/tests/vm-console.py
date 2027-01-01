"""Run a command in the Sprintmind VM through its console, where root is signed in.

usage: vm-console <seconds> <command>

Prints the command's output and exits with its exit code.
"""

import base64
import re
import secrets
import socket
import sys
import time

SOCKET = "/run/sprintmind-vm/console"


def read_until(console, pattern, end):
    """What the console says up to a match of pattern, or None after `end`."""
    said = ""
    while time.monotonic() < end:
        try:
            data = console.recv(65536)
        except TimeoutError:
            continue
        if not data:
            raise ConnectionError("the console was closed")
        said += data.decode(errors="replace").replace("\r", "")
        if match := re.search(pattern, said, re.DOTALL):
            return match
    return None


def send(console, text, end):
    """Type text, and wait for room until `end` when the console is full."""
    data = text.encode()
    while data and time.monotonic() < end:
        try:
            data = data[console.send(data):]
        except TimeoutError:
            continue


def connect(console, end):
    """Connect to the VM, which has no console yet right after its service started."""
    end = min(end, time.monotonic() + 120)
    while True:
        try:
            return console.connect(SOCKET)
        except (FileNotFoundError, ConnectionRefusedError):
            if time.monotonic() > end:
                sys.exit("the VM has no console")
            time.sleep(1)


def run(timeout, command):
    end = time.monotonic() + timeout
    # The console repeats what is typed. The quotes keep these marks, which
    # the shell joins, apart from their own echo.
    a, b = secrets.token_hex(4), secrets.token_hex(4)
    with socket.socket(socket.AF_UNIX) as console:
        connect(console, end)
        console.settimeout(1)
        # Nobody reads the console while the VM is starting. In a slow VM that
        # takes so long that the marks fill it up.
        while time.monotonic() < end:
            attempt = min(end, time.monotonic() + 10)
            send(console, f"\r echo {a}''{b}-ready\r", attempt)
            if read_until(console, f"{a}{b}-ready", attempt):
                break
        else:
            sys.exit("the VM's console does not answer")
        script = base64.b64encode(command.encode()).decode()
        send(
            console,
            f" echo {a}''{b}-begin; echo {script} | base64 -d | bash 2>&1;"
            f" rc=$?; echo; echo {a}''{b}-end-$rc\r",
            end,
        )
        return read_until(console, f"{a}{b}-begin\n(.*)\n{a}{b}-end-([0-9]+)\n", end)


if __name__ == "__main__":
    result = run(float(sys.argv[1]), sys.argv[2])
    if result is None:
        sys.exit("the command did not end in time")
    print(result[1])
    sys.exit(int(result[2]))
