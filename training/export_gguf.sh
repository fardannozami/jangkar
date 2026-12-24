#!/bin/sh
# Merge out/adapter into the model and write a Q4_K_M GGUF plus a Modelfile for Ollama.
#   sh training/export_gguf.sh out jangkar-qwen3-4b [scratch folder]
# Needs Linux x64, the packages of requirements.txt and 20 GB of free disk.
set -eu
out=$1 name=$2 tmp=${3:-$1} tag=b13705
here=$(dirname "$0") work="$tmp/llama.cpp"

if [ ! -f "$work/ready" ]; then
	mkdir -p "$work/src" "$work/bin"
	curl -fsSL "https://github.com/ggml-org/llama.cpp/archive/refs/tags/$tag.tar.gz" | tar -xz --strip-components=1 -C "$work/src"
	curl -fsSL "https://github.com/ggml-org/llama.cpp/releases/download/$tag/llama-$tag-bin-ubuntu-x64.tar.gz" | tar -xz -C "$work/bin"
	touch "$work/ready"
fi

python3 "$here/train.py" --merge --out "$out" --merged "$tmp/merged"
PYTHONPATH="$work/src/gguf-py" python3 "$work/src/convert_hf_to_gguf.py" "$tmp/merged" --outtype f16 --outfile "$tmp/f16.gguf"
quantize=$(find "$work/bin" -name llama-quantize -type f | head -n 1)
LD_LIBRARY_PATH=$(dirname "$quantize") "$quantize" "$tmp/f16.gguf" "$out/$name.gguf" Q4_K_M

sed "s|@MODEL@|$name.gguf|" "$here/Modelfile" > "$out/Modelfile"
ls -l "$out/$name.gguf" "$out/Modelfile"
