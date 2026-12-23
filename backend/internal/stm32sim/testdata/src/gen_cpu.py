"""Writes NAME.s, a program that executes random Thumb-2 instructions and stores all registers
after each one, and NAME.idx, which lists them. run_cpu.sh runs it in QEMU to get the expected
results. Encodings the architecture leaves unpredictable are filtered out.
  gen_cpu.py SEED CPU FPU NAME"""
import random,subprocess,re,sys,struct
seed,cpu,fpu,name=int(sys.argv[1]),sys.argv[2],sys.argv[3],sys.argv[4]
random.seed(seed)
def rnd():
    k=random.random()
    if k<.45: # 16-bit data processing
        return [random.choice([random.randrange(0,0x4800),random.randrange(0xB200,0xB300),random.randrange(0xBA00,0xBB00)])]
    if k<.8:
        return [random.choice([random.randrange(0xEA00,0xEC00),random.randrange(0xF000,0xF800),random.randrange(0xFA00,0xFC00)]),random.randrange(0x10000)&(0x7FFF if random.random()<.6 else 0xFFFF)]
    return [random.choice([0xEE00,0xEE00,0xFE00])|random.randrange(256),random.randrange(16)<<12|(0xA00 if random.random()<.55 else 0xB00)|random.randrange(256)]
c=[rnd() for _ in range(60000)]
open(name+'.t.s','w').write('.syntax unified\n.thumb\n'+''.join(('.inst.n %#x'%x[0] if len(x)==1 else '.inst.w %#x'%(x[0]<<16|x[1]))+'\n.inst.n 0xbf00\n' for x in c))
subprocess.check_call(f'arm-none-eabi-as -mcpu={cpu} -mfpu={fpu} {name}.t.s -o {name}.t.o',shell=True)
# mark as thumb code
out=subprocess.check_output(f'arm-none-eabi-objdump -d -M force-thumb {name}.t.o',shell=True,text=True)
ok={}
for l in out.splitlines():
    m=re.match(r'\s*([0-9a-f]+):\t([0-9a-f ]+?)\s*\t(.*)',l)
    if m: ok[int(m[1],16)]=(len(m[2].replace(' ',''))//4,m[3])
addr=0;ints=[];fps=[]
bad=re.compile(r'UNDEFINED|UNPREDICTABLE|unpredictable|undefined|\bsp\b|\bpc\b|\blr\b|\bip\b|^b(?!ic|fi|fc[. ])|^cb|^msr|^mrs|^cps|^nop|^it|^ldr|^str|^ldm|^stm|^push|^pop|^svc|^udf|^bkpt|^hint|^dsb|^isb|^dmb|^clrex|^sev|^wf|^yield|^pld|^\.|^mcr|^mrc|^cdp|^ldc|^stc|^vmsr|^vmrs|^sg|^tt|^vseleq.*q|bf16|^vins|^vmovx|^vlldm|^crc|^cx|^vcx|^hlt|^vmov\.[us]?(8|16) |^vdup|^setpan|^setend|^crc32|^vjcvt|^vfmal|^vfmsl|^vdot|^vudot|^vsdot|^vcmla|^vcadd|^lsll|^asrl|^csel|^csinc|^csinv|^csneg|^cset|^cinc|^cinv|^cneg|^uqrshl|^sqrshr|^uqshl|^sqshl|^urshr|^srshr|^smc|^hvc|^eret|^dcps|^rfe|^srs|^subs.*pc|^bxj|^dls|^wls|^le |^vscc|^dfb|^ssbb|^pssbb|^csdb|^esb|^tsb|^bti|^pac|^aut')
for x in c:
    e=ok.get(addr)
    if e and e[0]==len(x):
        t=e[1].replace('\t',' ')
        d=re.findall(r'\bd(\d+)',t)
        if (len(x)==2 and x[0]>>8==0xEE and x[1]&16 and x[1]&0x6F) or (len(x)==2 and x[0]&0xFFB0==0xEEB0 and not x[1]&16 and ((x[0]&15==5 and x[1]&0x2F) or (not x[1]&64 and x[1]&0xA0))) or ('sp' in fpu and (t.startswith('vrint') or d or x[0]>>12==15 and t[0]=='v')):
            addr+=2*len(x)+2; continue
        if not bad.search(t) and not any(int(q)>15 for q in d):
            # skip encodings objdump accepts but the architecture leaves unpredictable
            bf=re.match(r'[su]bfx.*#(\d+), #(\d+)',t)
            if bf and int(bf[1])+int(bf[2])>32 or re.match(r'bf[ic].*#-',t) or (x[0]&0xFBF0==0xF360 and (x[1]>>10&28|x[1]>>6&3)>(x[1]&31)): addr+=2*len(x)+2; continue
            rl=re.match(r'(smull|umull|smlal\w*|umlal|umaal|smlsld\w*) (r\d+), (r\d+)',t)
            if not(rl and rl[2]==rl[3]):
                (fps if t[0]=='v' else ints).append((x,t))
    addr+=2*len(x)+2
MEM=[]
for i in range(200):
    a,b,cc,d=random.sample(range(0,12),4); MEM.append((b,random.randrange(14),a,cc,d,random.sample([r for r in range(8) if r!=b],3),random.randrange(0,64)*4))
random.shuffle(ints);random.shuffle(fps)
ints,fps=ints[:1100],fps[:500]
def memtxt(b,k,a,cc,d,lo,im):
    b2=f'r{b}'
    return [f'str r{a},[{b2},#{im}]\nldr r{cc},[{b2},#{im}]',f'strb r{a},[{b2},#{im+1}]\nldrsb r{cc},[{b2},#{im+1}]',
     f'strh r{a},[{b2},#{im+2}]\nldrsh.w r{cc},[{b2},#{im+2}]',f'strd r{a},r{cc},[{b2},#{im}]!\nldrd r{d},r{cc},[{b2}],#-8',
     f'ldrb r{cc},[{b2},#-{im&255 or 1}]\nldrh r{d},[{b2}],#{im&255 or 1}',f'ldr r{cc},[{b2},#{im&255 or 1}]!',
     f'stmdb {b2}!,{{r{min(a,cc)},r{max(a,cc)}}}\nldmia {b2}!,{{r{min(d,cc)},r{max(d,cc)}}}',
     f'push {{r{lo[0]}}}\npop {{r{lo[1]}}}',f'ldrex r{a},[{b2},#{im}]\nstrex r{d},r{cc},[{b2},#{im}]',
     f'and r{a},r{a},#15\nldr r{cc},[{b2},r{a},lsl #2]\nstrh r{cc},[{b2},r{a},lsl #1]\nldrb.w r{d},[{b2},r{a}]',
     f'cmp r{a},r{cc}\nite gt\nmovgt r{d},#1\naddle r{d},r{a},r{cc}',
     f'cmp r{a},r{cc}\nittee cs\nmovcs r{d},#1\nlslcs r{lo[0]},r{lo[1]},#2\naddcc r{d},r{a},r{cc}\nmvncc r{cc},r{a}',
     f'cbz r{lo[0]},1f\nadds r{lo[1]},#1\n1:\nbne 2f\nadd r{d},#7\n2:\nbls.w 3f\nsub r{d},#9\n3:',
     f'vstr s{a},[{b2},#{im}]\nvldr s{cc},[{b2},#{im}]\nvstmia {b2}!,{{s{a}-s{a+3}}}\nvldmdb {b2}!,{{s{cc}-s{cc+2}}}\nvmov r{d},s{cc}'][k]
tests=[('i',x,t) for x,t in ints]+[('f',x,t) for x,t in fps]+[('m',m,memtxt(*m).replace('\n','; ')) for m in MEM]
random.shuffle(tests)
def word():
    return random.choice([random.getrandbits(32),random.getrandbits(32),random.randrange(64),0x80000000,0xFFFFFFFF,0x7FFFFFFF,0,random.getrandbits(16)<<16])
def fword():
    return random.choice([random.getrandbits(32),struct.unpack('I',struct.pack('f',random.uniform(-1e3,1e3)))[0],struct.unpack('I',struct.pack('f',random.randrange(-9,9)))[0],struct.unpack('I',struct.pack('f',random.uniform(-3e9,5e9)))[0]])
o=['.syntax unified','.thumb','.section .text','.word 0x200FFF00','.word start+1','.rept 14','.word fault+1','.endr','.thumb_func','fault: cpsid i','b .','.thumb_func','start:',
 'ldr r0,=0xE000ED88','ldr r1,=0xF00000','str r1,[r0]','dsb','isb','ldr r0,=0x2000000','vmsr fpscr,r0','ldr lr,=0x20001000']
data=[];idx=[]
for i,(k,x,t) in enumerate(tests):
    if i%4==0 or k=='m':
        o+=[f'ldr r12,=(seed+{len(data)*4})','ldmia r12!,{r0}','msr apsr_nzcvqg,r0','ldmia r12!,{r0-r11}']
        data+=[random.getrandbits(32)&0xF80F0000]+[word() for _ in range(12)]
        if k=='m': o+=[f'ldr r{x[0]},=0x20000800']
    if k=='f':
        o+=[f'ldr r12,=(seed+{len(data)*4})','vldmia r12,{s0-s31}']
        for _ in range(16):
            if fpu!='fpv4-sp-d16' and random.random()<.5:
                v=struct.pack('d',random.choice([random.uniform(-1e3,1e3),random.uniform(-5e9,5e9),float(random.randrange(-9,9)),random.uniform(-1,1)*10.0**random.randrange(-40,40)])); data+=list(struct.unpack('II',v))
            else: data+=[fword(),fword()]
    if k=='m': o+=[memtxt(*x)]
    else: o+=['.inst.n %#x'%x[0] if len(x)==1 else '.inst.w %#x'%(x[0]<<16|x[1])]
    o+=['stmia lr!,{r0-r11}','mrs r12,apsr','str r12,[lr],#4']
    if k=='f': o+=['vmrs r12,fpscr','and r12,#0xF0000000','str r12,[lr],#4','vstmia lr!,{s0-s31}']
    idx.append(f'{k} {t} <'+('' if k=='m' else ' '.join('%04x'%y for y in x))+'>')
    if i%60==59: o+=['b 9f','.ltorg','9:']
o+=['cpsid i','b .','.ltorg','.align 2','seed:']+['.word %#x'%d for d in data]
open(name+'.s','w').write('\n'.join(o)+'\n'); open(name+'.idx','w').write('\n'.join(idx)+'\n')
print(name,len(ints),len(fps),len(MEM))
