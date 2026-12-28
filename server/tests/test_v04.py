from conftest import H

JPEG = b"\xff\xd8\xff\xe0" + b"\x00" * 400 + b"\xff\xd9"


def enroll_android(app, admin, name="Pixel"):
    code = admin.post("/api/enrollment-codes", json={}, headers=H).get_json()["code"]
    r = app.test_client().post("/api/agent/enroll", json={
        "code": code, "name": name, "hostname": "pixel", "managed_users": ["owner"],
        "agent_version": "0.4.0", "kind": "android"})
    assert r.status_code == 200, r.get_json()
    return r.get_json()


def auth(tok):
    return {"Authorization": f"Bearer {tok}"}


def shot(app, tok, data=JPEG, **h):
    return app.test_client().post("/api/agent/screenshot", data=data, headers={**auth(tok), **h})


def test_android_enroll_defaults(app, admin, enroll):
    e = enroll_android(app, admin)
    assert e["policy"]["screenshots"] == {"interval_minutes": 5}
    d = admin.get(f"/api/devices/{e['device_id']}").get_json()
    assert d["kind"] == "android" and d["screenshots"]["count"] == 0 and d["screenshots"]["retention_days"] == 7
    w = enroll()
    assert "screenshots" not in w["policy"]
    assert admin.get(f"/api/devices/{w['device_id']}").get_json()["kind"] == "windows"
    code = admin.post("/api/enrollment-codes", json={}, headers=H).get_json()["code"]
    assert app.test_client().post("/api/agent/enroll", json={"code": code, "managed_users": ["x"], "kind": "toaster"}).status_code == 400


def test_upload_list_fetch_delete(app, admin):
    e = enroll_android(app, admin)
    did = e["device_id"]
    r = shot(app, e["token"], **{"X-App-Label": "Chrome"})
    assert r.status_code == 200
    lst = admin.get(f"/api/devices/{did}/screenshots").get_json()["screenshots"]
    assert len(lst) == 1 and lst[0]["app_label"] == "Chrome"
    img = admin.get(lst[0]["url"])
    assert img.status_code == 200 and img.data == JPEG and img.mimetype == "image/jpeg"
    assert admin.get(f"/api/devices/{did}").get_json()["screenshots"]["count"] == 1
    assert admin.delete(f"/api/devices/{did}/screenshots", headers=H).get_json() == {"deleted": 1}
    assert admin.get(lst[0]["url"]).status_code == 404


def test_upload_validation_and_auth(app, admin, enroll):
    e = enroll_android(app, admin)
    assert shot(app, e["token"], data=b"not an image" * 50).status_code == 400
    assert shot(app, e["token"], data=b"\xff\xd8\xff" + b"A" * 3_200_000 + b"\xff\xd9").status_code == 413
    assert shot(app, "wrong").status_code == 401
    assert app.test_client().post("/api/agent/screenshot", data=JPEG).status_code == 401
    w = enroll()
    assert shot(app, w["token"]).status_code == 400   # Windows devices cannot upload
    c = app.test_client()
    assert c.get(f"/api/devices/{e['device_id']}/screenshots").status_code == 401   # not logged in
    assert c.get("/api/screenshots/1.jpg").status_code == 401


def test_retention_seven_days(app, admin, clock):
    e = enroll_android(app, admin)
    did = e["device_id"]
    shot(app, e["token"])
    clock.advance(days=6)
    shot(app, e["token"])
    assert len(admin.get(f"/api/devices/{did}/screenshots").get_json()["screenshots"]) == 2
    clock.advance(days=2)    # first is now 8 days old
    lst = admin.get(f"/api/devices/{did}/screenshots").get_json()["screenshots"]
    assert len(lst) == 1
    import pathlib
    files = list(pathlib.Path(app.config["DATA_DIR"], "screenshots", str(did)).glob("*.jpg"))
    assert len(files) == 1


def test_interval_setting(app, admin, enroll):
    e = enroll_android(app, admin)
    did = e["device_id"]
    r = admin.put(f"/api/devices/{did}/screenshots", json={"interval_minutes": 10}, headers=H).get_json()
    assert r["screenshots"]["interval_minutes"] == 10
    pol = app.test_client().post("/api/agent/sync", json={}, headers=auth(e["token"])).get_json()["policy"]
    assert pol["screenshots"] == {"interval_minutes": 10}
    for bad in (-1, 61, "5", True, None):
        assert admin.put(f"/api/devices/{did}/screenshots", json={"interval_minutes": bad}, headers=H).status_code == 400
    assert admin.put(f"/api/devices/{did}/screenshots", json={"interval_minutes": 0}, headers=H).status_code == 200
    w = enroll()
    assert admin.put(f"/api/devices/{w['device_id']}/screenshots", json={"interval_minutes": 5}, headers=H).status_code == 400


def test_live_frames_only_while_active(app, admin, clock):
    e = enroll_android(app, admin)
    did, tok = e["device_id"], e["token"]
    c = app.test_client()
    assert c.post("/api/agent/live-frame", data=JPEG, headers=auth(tok)).status_code == 409
    r = admin.post(f"/api/devices/{did}/live-view", json={"minutes": 5}, headers=H).get_json()
    assert r["live_view_url"] is None and r["live_frames"] is True
    assert admin.get(f"/api/devices/{did}/live-frame").status_code == 404
    assert c.post("/api/agent/live-frame", data=JPEG, headers=auth(tok)).status_code == 200
    assert c.post("/api/agent/live-frame", data=b"junk" * 100, headers=auth(tok)).status_code == 400
    f = admin.get(f"/api/devices/{did}/live-frame")
    assert f.status_code == 200 and f.data == JPEG and "no-store" in f.headers["Cache-Control"]
    clock.advance(seconds=30)
    assert admin.get(f"/api/devices/{did}/live-frame").status_code == 404    # stale
    c.post("/api/agent/live-frame", data=JPEG, headers=auth(tok))
    admin.post(f"/api/devices/{did}/live-view/end", json={}, headers=H)
    assert admin.get(f"/api/devices/{did}/live-frame").status_code == 404
    assert c.post("/api/agent/live-frame", data=JPEG, headers=auth(tok)).status_code == 409
    # a new session never shows the old frame
    admin.post(f"/api/devices/{did}/live-view", json={"minutes": 5}, headers=H)
    assert admin.get(f"/api/devices/{did}/live-frame").status_code == 404


def test_live_frame_expires_with_session(app, admin, clock):
    e = enroll_android(app, admin)
    admin.post(f"/api/devices/{e['device_id']}/live-view", json={"minutes": 1}, headers=H)
    app.test_client().post("/api/agent/live-frame", data=JPEG, headers=auth(e["token"]))
    clock.advance(seconds=61)
    assert admin.get(f"/api/devices/{e['device_id']}/live-frame").status_code == 404
    assert app.test_client().post("/api/agent/live-frame", data=JPEG, headers=auth(e["token"])).status_code == 409


def test_remove_device_deletes_images(app, admin):
    import pathlib
    e = enroll_android(app, admin)
    shot(app, e["token"])
    admin.delete(f"/api/devices/{e['device_id']}", headers=H)
    assert not list(pathlib.Path(app.config["DATA_DIR"], "screenshots").rglob("*.jpg"))
    assert admin.get("/api/screenshots/1.jpg").status_code == 404


def test_json_endpoints_still_limited(app, admin):
    r = app.test_client().post("/api/auth/login", json={"username": "parent", "password": "x" * 70000}, headers=H)
    assert r.status_code in (400, 401)
