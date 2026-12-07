"""Fake ITSM for screenshots and live checks. GET /api/sr/check?sr_id=SR-...
SR numbers starting with SR-2026- are approved; SR-PEND-* is pending (result false); others are unknown (404 result false)."""
import json, sys
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import urlparse, parse_qs

TOKEN = "itsm-demo-token"

class H(BaseHTTPRequestHandler):
    def log_message(self, *a):
        sys.stderr.write("ITSM %s %s auth=%s\n" % (self.command, self.path, "ok" if self.headers.get("Authorization") == "Bearer " + TOKEN else "missing"))
    def _send(self, status, body):
        data = json.dumps(body, ensure_ascii=False).encode()
        self.send_response(status)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)
    def do_GET(self):
        u = urlparse(self.path)
        if u.path != "/api/sr/check":
            return self._send(404, {"result": False, "message": "not found"})
        if self.headers.get("Authorization") != "Bearer " + TOKEN:
            return self._send(401, {"result": False, "message": "인증 실패"})
        sr = (parse_qs(u.query).get("sr_id") or [""])[0]
        if sr.startswith("SR-2026-"):
            return self._send(200, {"result": True, "message": "승인 완료", "data": {
                "purpose": "고객 상담 내용 요약", "dept": "고객지원팀", "rpm": 60, "monthly_tokens": 5000000,
                "apis": ["chat", "embedding"], "until": "2027-06-30"}})
        if sr.startswith("SR-PEND-"):
            return self._send(200, {"result": False, "message": "결재 대기 중인 SR입니다. 승인 후 다시 시도하세요."})
        return self._send(404, {"result": False, "message": "존재하지 않는 SR 번호입니다."})

HTTPServer(("127.0.0.1", int(sys.argv[1]) if len(sys.argv) > 1 else 18690), H).serve_forever()
