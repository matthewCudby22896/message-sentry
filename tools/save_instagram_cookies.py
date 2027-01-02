"""Saves an Instagram session from a browser, so message-sentry doesn't need to log in.

Log in to instagram.com, then find the cookies in the browser's developer tools:
  Chrome:  Application > Cookies > https://www.instagram.com
  Firefox: Storage > Cookies > https://www.instagram.com

Then run this with IG_USERNAME set to the same value message-sentry uses:
  python3 tools/save_instagram_cookies.py

What you enter isn't shown. mid, ig_did and datr are optional, so leave them empty if they're missing.
Logging out in the browser ends the session here too.
"""

import getpass
import hashlib
import json
import os

NAMES = ["sessionid", "csrftoken", "ds_user_id", "mid", "ig_did", "datr"]

cookies = {name: value for name in NAMES if (value := getpass.getpass(f"{name}: ").strip())}

# This must match getSessionPath in instagramclient.go.
filename = hashlib.sha256(os.environ["IG_USERNAME"].lower().encode()).hexdigest() + ".json"
path = os.path.expanduser("~/.local/share/message-sentry/" + filename)

# The cookies give full access to the account, so only the user can read the file.
with os.fdopen(os.open(path, os.O_WRONLY | os.O_CREAT | os.O_TRUNC, 0o600), "w") as file:
    json.dump(cookies, file)
print("saved", ", ".join(cookies))
