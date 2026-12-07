import json, struct, sys, datetime, pathlib
here = pathlib.Path(__file__).parent
def dims(name):
    d = open(here / "shots" / name, "rb").read(24)
    return struct.unpack(">II", d[16:24])
ORIG = {"02-keys-empty.png": 2560, "06-list.png": 2560, "09-admin.png": 2560, "10-admin-fields.png": 1952}
def crop(name, x, y, w, h, width="100%", caption=""):
    nw, nh = dims(name)
    k = nw / ORIG.get(name, nw)  # crops are given in full-size (2x) pixels
    x, y, w, h = round(x * k), round(y * k), round(w * k), round(h * k)
    w = min(w, nw - x); h = min(h, nh - y)
    style = f"width:{width};margin-left:auto;margin-right:auto;aspect-ratio:{w}/{h};position:relative;overflow:hidden"
    img = f'<img src="shots/{name}" style="position:absolute;max-width:none;width:{nw / w * 100:.3f}%;left:{-x / w * 100:.3f}%;top:{-y / h * 100:.3f}%" alt="">'
    cap = f'<div class="caption">{caption}</div>' if caption else ""
    return f'<div class="shot" style="{style}">{img}</div>{cap}'
shots = {
  "SHOT_MENU": crop("08-menu.png", 1400, 0, 1160, 1180, "66%", "로그인 뒤: 오른쪽 위 프로필(이름 첫 글자)을 누르면 가이드를 열거나 내려받을 수 있습니다."),
  "SHOT_LOGIN": crop("01-login.png", 720, 190, 1120, 1260, "66%", "로그인 화면 아래쪽의 API 키 발급 가이드 링크"),
  "SHOT_KEYS_EMPTY": crop("02-keys-empty.png", 0, 0, 2560, 1300, "100%", "사용자 콘솔 → API 키"),
  "SHOT_DIALOG": crop("03-dialog.png", 0, 0, 1216, 1560, "64%", "키 발급 창: SR 번호와 키 이름을 넣습니다."),
  "SHOT_VERIFIED": crop("04-verified.png", 0, 0, 1216, 1440, "64%", "SR 확인 결과: ITSM 이 알려 준 값과, 발급하면 키에 적용될 값"),
  "SHOT_SECRET": crop("05-secret.png", 0, 0, 1216, 1404, "64%", "발급 직후 한 번만 보이는 비밀값 (그림에서는 가렸습니다)"),
  "SHOT_LIST": crop("06-list.png", 480, 0, 2080, 1100, "100%", "키 목록: SR 번호, 상태, 확인 시각, 권한과 만료"),
  "SHOT_REJECTED": crop("07-rejected.png", 0, 0, 1216, 740, "64%", "승인되지 않은 SR 의 예: ITSM 이 알려 준 사유가 함께 보입니다."),
  "SHOT_ADMIN": crop("09-admin.png", 470, 120, 2090, 1700, "100%", "접근 관리 → ITSM SR 연동"),
  "SHOT_FIELDS": crop("10-admin-fields.png", 0, 0, 1952, 1652, "88%", "반환 필드 정의 예"),
}
html = (here / "guide.html").read_text()
for k, v in shots.items():
    html = html.replace("{{" + k + "}}", v)
html = html.replace("{{VERSION}}", sys.argv[1] if len(sys.argv) > 1 else "v0.86.189")
html = html.replace("{{DATE}}", datetime.date.today().strftime("%Y년 %-m월 %-d일"))
assert "{{" not in html, html[html.index("{{"):html.index("{{")+40]
(here / "guide.built.html").write_text(html)
print("built")
