#!/usr/bin/env python3
"""Generate the Probatio demo board (KiCad 10) from the official KiCad footprint library.

  12 V terminal -> LM2596S-5.0 buck -> 5 V -> ESP32 DevKit (30-pin, plugged into two sockets)
  ESP32 PWM -> IRLR7843 low-side MOSFET -> brushed motor terminal (flyback diode)
  I2C sensor header on the DevKit's 3V3, power LED

The motor switch node (/MOT_N) is deliberately routed with a 0.3 mm trace, and the 12 V feed
to the motor with a long 1.0 mm trace, so the demo shows Probatio catching current bottlenecks
that pass DRC. Zones are filled afterwards with `kicad-cli pcb drc --refill-zones --save-board`.

usage: generate.py [KICAD_FOOTPRINT_DIR] > probatio-demo.kicad_pcb
"""
import os
import sys
import uuid

FP_DIR = sys.argv[1] if len(sys.argv) > 1 else os.environ.get(
    "KICAD_FOOTPRINT_DIR", "/Applications/KiCad/KiCad.app/Contents/SharedSupport/footprints")

# ---------------------------------------------------------------- s-expressions

class Sym(str):
    """An unquoted atom."""


def parse(src):
    i, n = 0, len(src)

    def node():
        nonlocal i
        while src[i] in " \t\r\n":
            i += 1
        if src[i] == "(":
            i += 1
            out = []
            while True:
                while src[i] in " \t\r\n":
                    i += 1
                if src[i] == ")":
                    i += 1
                    return out
                out.append(node())
        if src[i] == '"':
            i += 1
            buf = []
            while src[i] != '"':
                if src[i] == "\\":
                    buf.append(src[i:i + 2])
                    i += 2
                    continue
                buf.append(src[i])
                i += 1
            i += 1
            return "".join(buf)
        j = i
        while src[i] not in " \t\r\n()":
            i += 1
        return Sym(src[j:i])

    return node()


def dump(x, ind=0):
    if isinstance(x, list):
        simple = all(not isinstance(k, list) for k in x)
        if simple:
            return "(" + " ".join(dump(k) for k in x) + ")"
        parts = [dump(k, ind + 1) for k in x]
        out = "(" + parts[0]
        for k, p in zip(x[1:], parts[1:]):
            out += "\n" + "\t" * (ind + 1) + p if isinstance(k, list) else " " + p
        return out + "\n" + "\t" * ind + ")"
    if isinstance(x, Sym):
        return str(x)
    if isinstance(x, (int, float)):
        return fmt(x)
    return '"' + x.replace('"', '\\"') + '"'


def fmt(v):
    s = f"{v:.4f}".rstrip("0").rstrip(".")
    return s if s not in ("-0", "") else "0"


def S(*a):
    return [Sym(a[0])] + [Sym(fmt(v)) if isinstance(v, (int, float)) else v for v in a[1:]]


def uid():
    return S("uuid", str(uuid.uuid4()))


# ---------------------------------------------------------------- footprints

def footprint(lib, name, ref, value, x, y, rot=0, nets=None):
    path = os.path.join(FP_DIR, lib + ".pretty", name + ".kicad_mod")
    fp = parse(open(path, encoding="utf-8").read())
    nets = nets or {}
    body = [k for k in fp[2:] if not (isinstance(k, list) and k[0] in ("version", "generator", "generator_version", "layer"))]
    at = S("at", x, y, rot) if rot else S("at", x, y)
    out = [Sym("footprint"), f"{lib}:{name}", S("layer", "F.Cu"), uid(), at]
    for k in body:
        if isinstance(k, list) and k[0] == "property":
            if k[1] == "Reference":
                k[2] = ref
            elif k[1] == "Value":
                k[2] = value
        if isinstance(k, list) and k[0] == "pad":
            if rot:
                for c in k:
                    if isinstance(c, list) and c[0] == "at":
                        if len(c) == 3:
                            c.append(Sym(fmt(rot)))
                        else:
                            c[3] = Sym(fmt((float(c[3]) + rot) % 360))
            net = nets.get(str(k[1]))
            if net:
                k.append(S("net", net))
            k.append(uid())
        out.append(k)
    return out


# ---------------------------------------------------------------- the board

X0, Y0, X1, Y1 = 100, 100, 200, 175
items = []


def fpadd(*a, **kw):
    items.append(footprint(*a, **kw))


fpadd("TerminalBlock_Phoenix", "TerminalBlock_Phoenix_MKDS-1,5-2-5.08_1x02_P5.08mm_Horizontal", "J1", "PWR_IN 12V", 106, 106, nets={"1": "+12V", "2": "GND"})
fpadd("Capacitor_SMD", "CP_Elec_8x10", "C1", "220uF 25V", 108, 122, nets={"1": "+12V", "2": "GND"})
fpadd("Package_TO_SOT_SMD", "TO-263-5_TabPin3", "U1", "LM2596S-5.0", 128, 124, nets={"1": "+12V", "2": "/SW", "3": "GND", "4": "+5V", "5": "GND"})
fpadd("Inductor_SMD", "L_12x12mm_H6mm", "L1", "33uH 3A", 128, 142, nets={"1": "/SW", "2": "+5V"})
fpadd("Diode_SMD", "D_SMA", "D2", "SS54", 110, 140, rot=180, nets={"1": "/SW", "2": "GND"})
fpadd("Capacitor_SMD", "CP_Elec_8x10", "C2", "470uF 10V", 128, 160, nets={"1": "+5V", "2": "GND"})
fpadd("Resistor_SMD", "R_0805_2012Metric", "R3", "1k", 114, 152, rot=180, nets={"1": "+5V", "2": "/LED_A"})
fpadd("LED_SMD", "LED_0805_2012Metric", "D4", "PWR LED", 109, 152, nets={"1": "GND", "2": "/LED_A"})

esp_l = {"5": "/PWM", "14": "GND", "15": "+5V"}
esp_r = {"2": "/SDA", "3": "/SCL", "14": "GND", "15": "+3V3"}
fpadd("Connector_PinSocket_2.54mm", "PinSocket_1x15_P2.54mm_Vertical", "J2", "ESP32_DEVKIT_LEFT", 152, 128, nets=esp_l)
fpadd("Connector_PinSocket_2.54mm", "PinSocket_1x15_P2.54mm_Vertical", "J3", "ESP32_DEVKIT_RIGHT", 177.4, 128, nets=esp_r)

fpadd("TerminalBlock_Phoenix", "TerminalBlock_Phoenix_MKDS-1,5-2-5.08_1x02_P5.08mm_Horizontal", "J4", "MOTOR 3A", 176, 106, nets={"1": "/MOT_N", "2": "+12V"})
fpadd("Package_TO_SOT_SMD", "TO-252-2", "Q1", "IRLR7843", 160, 112, nets={"1": "/GATE", "2": "/MOT_N", "3": "GND"})
fpadd("Diode_SMD", "D_SMA", "D3", "SS34", 178.5, 114, rot=180, nets={"1": "+12V", "2": "/MOT_N"})
fpadd("Resistor_SMD", "R_0805_2012Metric", "R1", "100R", 150, 120, nets={"1": "/PWM", "2": "/GATE"})
fpadd("Resistor_SMD", "R_0805_2012Metric", "R2", "100k", 150, 114, nets={"1": "GND", "2": "/GATE"})
fpadd("Connector_PinHeader_2.54mm", "PinHeader_1x04_P2.54mm_Vertical", "J5", "I2C_SENSOR", 194, 130, nets={"1": "+3V3", "2": "GND", "3": "/SDA", "4": "/SCL"})
for i, (hx, hy) in enumerate([(104, 171), (196, 171), (196, 104)], 1):
    fpadd("MountingHole", "MountingHole_3.2mm_M3", f"H{i}", "MountingHole", hx, hy)


def track(net, w, layer, *pts):
    for a, b in zip(pts, pts[1:]):
        items.append([Sym("segment"), S("start", *a), S("end", *b), S("width", w), S("layer", layer), S("net", net), uid()])


def via(net, x, y):
    items.append([Sym("via"), S("at", x, y), S("size", 0.7), S("drill", 0.35), S("layers", "F.Cu", "B.Cu"), S("net", net), uid()])


# 12 V input -> C1, U1 (1.5 mm)
track("+12V", 1.5, "F.Cu", (106, 106), (106, 118.5))
track("+12V", 1.5, "F.Cu", (106, 118.5), (106, 121))
track("+12V", 1.5, "F.Cu", (106, 118.5), (120.35, 118.5), (120.35, 120.6))
# 12 V to the motor terminal: long 1.0 mm run on the bottom layer (marginal for 3 A)
track("+12V", 1.0, "B.Cu", (106, 106), (106, 103), (168, 103))
track("+12V", 1.0, "B.Cu", (168, 103), (181.08, 103), (181.08, 106))
track("+12V", 1.0, "F.Cu", (181.08, 106), (181.08, 114), (180.5, 114))
# switch node
track("/SW", 1.0, "F.Cu", (118.5, 122.3), (116, 122.3), (116, 140))
track("/SW", 1.0, "F.Cu", (116, 140), (112, 140))
track("/SW", 1.0, "F.Cu", (116, 140), (116, 142), (123.05, 142))
# feedback (LM2596-5.0: FB to the output)
track("+5V", 0.3, "F.Cu", (118.5, 125.7), (117.5, 125.7), (117.5, 134), (135.5, 134), (135.5, 142), (133.5, 142))
# 5 V rail: L1 -> C2, LED, ESP32 VIN
track("+5V", 1.0, "F.Cu", (133, 143.5), (137, 143.5), (137, 152))
track("+5V", 1.0, "F.Cu", (137, 152), (124.75, 152))
track("+5V", 1.0, "F.Cu", (124.75, 152), (124.75, 160))
track("+5V", 0.5, "F.Cu", (124.75, 152), (115.2, 152))
track("+5V", 1.0, "F.Cu", (137, 152), (137, 166), (152, 166), (152, 163.56))
track("/LED_A", 0.3, "F.Cu", (113.0875, 152), (109.9375, 152))
# motor switch node: 0.3 mm (the deliberate bottleneck)
track("/MOT_N", 0.3, "F.Cu", (176, 106), (176, 110))
track("/MOT_N", 0.3, "F.Cu", (176, 110), (176, 114), (176.5, 114))
track("/MOT_N", 0.3, "F.Cu", (176, 110), (163, 110))
# gate drive
track("/PWM", 0.25, "F.Cu", (149.0875, 120), (147, 120), (147, 138.16), (152, 138.16))
track("/GATE", 0.25, "F.Cu", (150.9125, 120), (152.5, 120), (152.5, 114))
track("/GATE", 0.25, "F.Cu", (152.5, 114), (152.5, 109.72), (154.96, 109.72))
track("/GATE", 0.25, "F.Cu", (150.9125, 114), (152.5, 114))
# I2C sensor: 3V3 on the bottom layer, SDA/SCL on top
track("+3V3", 0.5, "B.Cu", (177.4, 163.56), (177.4, 167), (186, 167), (186, 130), (194, 130))
track("/SDA", 0.25, "F.Cu", (177.4, 130.54), (185, 130.54), (185, 135.08), (194, 135.08))
track("/SCL", 0.25, "F.Cu", (177.4, 133.08), (181, 133.08), (181, 137.62), (194, 137.62))
# ground stitching
for vx, vy in [(155, 117), (140, 125), (140, 150), (120, 150), (112, 132), (190, 160), (165, 168), (145, 108), (190, 112), (114, 112)]:
    via("GND", vx, vy)


def zone(layer):
    m = 0.5
    return [Sym("zone"), S("net", "GND"), S("layer", layer), uid(), S("hatch", Sym("edge"), 0.5),
            [Sym("connect_pads"), S("clearance", 0.3)], S("min_thickness", 0.25),
            [Sym("fill"), Sym("yes"), S("thermal_gap", 0.4), S("thermal_bridge_width", 0.5)],
            [Sym("polygon"), [Sym("pts"), S("xy", X0 + m, Y0 + m), S("xy", X1 - m, Y0 + m), S("xy", X1 - m, Y1 - m), S("xy", X0 + m, Y1 - m)]]]


board = [Sym("kicad_pcb"), S("version", Sym("20260206")), S("generator", "probatio-demo"), S("generator_version", "10.0"),
         [Sym("general"), S("thickness", 1.6)], S("paper", "A4"),
         [Sym("layers"), S("0", "F.Cu", Sym("signal")), S("2", "B.Cu", Sym("signal")), S("9", "F.Adhes", Sym("user"), "F.Adhesive"),
          S("11", "B.Adhes", Sym("user"), "B.Adhesive"), S("13", "F.Paste", Sym("user")), S("15", "B.Paste", Sym("user")),
          S("5", "F.SilkS", Sym("user"), "F.Silkscreen"), S("7", "B.SilkS", Sym("user"), "B.Silkscreen"), S("1", "F.Mask", Sym("user")),
          S("3", "B.Mask", Sym("user")), S("17", "Dwgs.User", Sym("user"), "User.Drawings"), S("19", "Cmts.User", Sym("user"), "User.Comments"),
          S("25", "Edge.Cuts", Sym("user")), S("27", "Margin", Sym("user")), S("31", "F.CrtYd", Sym("user"), "F.Courtyard"),
          S("29", "B.CrtYd", Sym("user"), "B.Courtyard"), S("35", "F.Fab", Sym("user")), S("33", "B.Fab", Sym("user"))],
         [Sym("setup"), S("pad_to_mask_clearance", 0)],
         [Sym("gr_rect"), S("start", X0, Y0), S("end", X1, Y1), [Sym("stroke"), S("width", 0.1), S("type", Sym("default"))], S("fill", Sym("no")), S("layer", "Edge.Cuts"), uid()],
         [Sym("gr_text"), "PROBATIO DEMO BOARD", S("at", 114, 170), S("layer", "F.SilkS"), uid(),
          [Sym("effects"), [Sym("font"), S("size", 1.5, 1.5), S("thickness", 0.25)], S("justify", Sym("left"))]],
         [Sym("gr_text"), "12V  BUCK 5V  ESP32  MOTOR 3A", S("at", 114, 166.5), S("layer", "F.SilkS"), uid(),
          [Sym("effects"), [Sym("font"), S("size", 1, 1), S("thickness", 0.15)], S("justify", Sym("left"))]],
         ] + items + [zone("F.Cu"), zone("B.Cu")]

sys.stdout.write(dump(board) + "\n")
