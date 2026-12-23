# run_cpu.sh SEED CPU FPU NAME MACHINE, in a container with gcc-arm-none-eabi, qemu-system-arm and
# python3; /w is the output directory and /src this one. See ../README.md.
set -e; cd /w
python3 /src/gen_cpu.py $1 $2 $3 $4
arm-none-eabi-as -mcpu=$2 -mfpu=$3 $4.s -o $4.o
arm-none-eabi-ld -Ttext=0 $4.o -o $4.elf 2>/dev/null; arm-none-eabi-objcopy -O binary $4.elf $4.bin
(sleep 6; echo "info registers"; sleep 0.2; echo "pmemsave 0x20000000 0xFF000 $4.ram"; sleep 1; echo quit) | timeout 30 qemu-system-arm -M $5 -kernel $4.elf -display none -serial none -monitor stdio | tr -d '\r' | grep -E "R1[2-5]|XPSR" | head -4
ls -la $4.bin $4.ram
