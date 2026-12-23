#!/usr/bin/env python3
"""Builds pins.json.gz from ST's published data (BSD-3-Clause / Apache-2.0):
  gen_pins.py <STM32_open_pin_data checkout> <directory with the cmsis-device-* checkouts>
Holds, per part number, the GPIO on every package pin and the timer channel behind each
alternate function, and per family the interrupt numbers of the timers and UARTs."""
import collections, glob, gzip, json, os, re, sys
import xml.etree.ElementTree as ET

pin_data, cmsis = sys.argv[1:3]
here = os.path.dirname(os.path.abspath(__file__))
FAMILIES = ['F0', 'F1', 'F3', 'F4', 'F7', 'G0', 'G4', 'L4']
NS = '{http://dummy.com}'

def timers(version):
    """GPIO name -> {alternate function: 'T1C1' / 'T1N1'}; for F1 the key is the remap value."""
    out = {}
    for pin in ET.parse(f'{pin_data}/mcu/IP/GPIO-{version}_Modes.xml').getroot().iter(NS + 'GPIO_Pin'):
        m = re.match(r'P[A-K]\d+', pin.get('Name'))
        if not m:
            continue
        for s in pin.iter(NS + 'PinSignal'):
            t = re.match(r'TIM(\d+)_CH(\d)(N?)', s.get('Name'))
            if not t:
                continue
            keys = [k.group(1) for v in s.iter(NS + 'PossibleValue') for k in [re.match(r'GPIO_AF(\d+)_', v.text)] if k]
            for b in s.iter(NS + 'RemapBlock'):
                r = re.search(r'REMAP(\d)$', b.get('Name'))
                keys.append(r.group(1) if r else '0')
            for k in keys:
                chan = f"T{t[1]}{'N' if t[3] else 'C'}{t[2]}"
                have = out.setdefault(m[0], {}).setdefault(k, '')
                if chan not in have.split(','):
                    out[m[0]][k] = f'{have},{chan}'.strip(',')
    return out

af, pkgs, mcus, seen = {}, [], [], {}
for f in sorted(glob.glob(f'{pin_data}/mcu/STM32*.xml')):
    root = ET.parse(f).getroot()
    fam = root.get('Family')[5:]
    fam = {'L4+': 'L4', 'F2': ''}.get(fam, fam)
    if fam not in FAMILIES:
        continue
    version = next(ip.get('Version') for ip in root.iter(NS + 'IP') if ip.get('Name') == 'GPIO')
    if version not in af:
        af[version] = timers(version)
    pads = {}
    for p in root.iter(NS + 'Pin'):
        m = re.match(r'P[A-K]\d+', p.get('Name'))
        name = m[0] if m else {'VSS': 'GND', 'VSSA': 'GND', 'VDD': 'VDD', 'VDDA': 'VDD'}.get(p.get('Name'), '')
        if name and p.get('Position') not in pads:
            pads[p.get('Position')] = name
    key = ' '.join(f'{k}={v}' for k, v in pads.items())
    if key not in seen:
        seen[key] = len(pkgs)
        pkgs.append(key)
    core = re.search(r'M\d+', root.find(NS + 'Core').text)[0]
    # STM32F103C(8-B)Tx -> STM32F103C[8B]T
    name = re.sub(r'\(([^)]*)\)', lambda m: '[' + m[1].replace('-', '') + ']', root.get('RefName'))
    # the x is the temperature grade; what follows (TxN) can be another pinout
    mcus.append({'n': name.replace('x', '?'), 'f': fam, 'c': core, 'a': version, 'p': seen[key]})

irq = {}
for fam in FAMILIES:
    votes = collections.defaultdict(collections.Counter)
    for h in glob.glob(f'{cmsis}/cmsis-device-{fam.lower()}/Include/stm32*.h'):
        for name, num in re.findall(r'^\s*(\w+)_IRQn\s*=\s*(\d+)', open(h, errors='replace').read(), re.M):
            d = re.match(r'(DMA\d)_(?:Channel|Stream|Ch)([\d_]+)', name)
            if d:
                more = re.search(r'DMA2_(?:Channel|Ch)([\d_]+)', name[4:])
                for unit, chans in [(d[1], d[2])] + ([('DMA2', more[1])] if more else []):
                    ns = [int(x) for x in chans.strip('_').split('_') if x]
                    for i in range(ns[0], ns[-1] + 1):
                        votes[f'{unit}_{i}'][int(num)] += 1
                continue
            parts = re.findall(r'(?<![A-Z])TIM\d+|(?:LP)?US?ART\d+(?:_\d)*|BRK|UP|CC|TRG|COM', name)
            cur = None
            for p in parts:
                if p.startswith('TIM'):
                    cur = p
                    rest = parts[parts.index(p) + 1:]
                    nxt = next((x for x in rest if not x.startswith('TIM')), None)
                    if rest and nxt and not rest[0].startswith('TIM'):
                        continue
                    votes[p][int(num)] += 1
                elif cur and p in ('UP', 'CC'):
                    votes[f'{cur}_{p}'][int(num)] += 1
                elif 'ART' in p:
                    base = re.match(r'(LP)?US?ART', p)[0]
                    nums = re.findall(r'\d+', p[len(base):])
                    if len(nums) == 2 and base == 'USART' and int(nums[1]) - int(nums[0]) > 1:
                        nums = [str(i) for i in range(int(nums[0]), int(nums[1]) + 1)]
                    for i in nums:
                        votes[('LPUART' if base == 'LPUART' else 'UART') + i][int(num)] += 1
    irq[fam] = {k: v.most_common(1)[0][0] for k, v in sorted(votes.items())}
    clash = {k: dict(v) for k, v in votes.items() if len(v) > 1}
    if clash:
        print(fam, 'differs between parts:', clash)

mcus.sort(key=lambda m: (-len(m['n'].split('?')[1]), m['n']))
data = json.dumps({'irq': irq, 'af': af, 'pkg': pkgs, 'mcu': mcus}, separators=(',', ':'), sort_keys=True).encode()
with open(f'{here}/pins.json.gz', 'wb') as out:
    out.write(gzip.compress(data, 9, mtime=0))
print(len(mcus), 'parts,', len(pkgs), 'pinouts,', len(af), 'GPIO versions,', len(data), 'bytes,', os.path.getsize(f'{here}/pins.json.gz'), 'compressed')
