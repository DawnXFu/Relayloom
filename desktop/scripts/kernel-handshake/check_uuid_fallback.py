"""Reproduce the UUID the kernel substitutes for an unparsable uuid string.

mihomo ``common/utils/uuid.go``:

    func UUIDMap(str string) uuid.UUID {
        u, err := uuid.FromString(str)
        if err != nil {
            return NewUUIDV5(uuid.Nil, str)   // SHA-1 over 16 zero bytes + name
        }
        return u
    }

``NewUUIDV5`` is the plain RFC 4122 v5 construction, so Python can reproduce it
byte for byte. If the value below equals what the controlled server observed on
the wire, the kernel's "fix up the uuid and keep going" behaviour is
deterministic and this boundary result is reproducible rather than luck.
"""
import hashlib

OBSERVED = "9b70e619d7b355b1b743756ebd573b4e"  # VLESS header the kernel sent for uuid "not-a-uuid"


def uuid_v5_nil(name: str) -> str:
    raw = bytearray(hashlib.sha1(b"\x00" * 16 + name.encode()).digest()[:16])
    raw[6] = (raw[6] & 0x0F) | 0x50          # version 5
    raw[8] = (raw[8] & 0x3F) | 0x80          # RFC 4122 variant
    return raw.hex()


for probe in ("not-a-uuid", "51111111-2222-3333-4444-555555555555"):
    print(f"{probe!r:42} -> {uuid_v5_nil(probe)}")
print(f"observed on the wire for 'not-a-uuid'       -> {OBSERVED}")
print("deterministic:", uuid_v5_nil("not-a-uuid") == OBSERVED)
