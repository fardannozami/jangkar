#!/bin/sh
# Fine-tune on a Colab T4 from this terminal, with Google's Colab CLI:
#   uv tool install google-colab-cli && colab sessions   # sign in once
#   sh training/colab.sh data out                        # train, export, download
# Extra arguments go to train.py, e.g. --max-steps 2 for a quick test. After a lost
# connection run it again: it reuses the session and finds the job still running.
# KEEP=1 keeps the GPU afterwards.
set -eu
data=$1 out=$2
shift 2
here=$(dirname "$0") s=jangkar name=jangkar-qwen3-4b
mkdir -p "$out"

run() { colab exec -s "$s" --timeout 120; }

if ! colab sessions | grep -q "\[$s\]"; then
	colab new -s "$s" --gpu T4
	echo 'import os; [os.makedirs(d, exist_ok=True) for d in ("/content/training", "/content/data")]' | run
	for f in train.py export_gguf.sh Modelfile requirements.txt; do colab upload -s "$s" "$here/$f" "/content/training/$f"; done
	for f in train.jsonl val.jsonl; do colab upload -s "$s" "$data/$f" "/content/data/$f"; done
	# The job must run inside the kernel: Colab deletes a runtime whose kernel is idle.
	# When this connection drops, the kernel carries on, so its result is not needed here.
	nohup colab exec -s "$s" --timeout 0 >/dev/null 2>&1 <<PY &
import subprocess
job = """cd /content && pip install -q -r training/requirements.txt \
&& python3 -u training/train.py --data data --out out $* \
&& sh training/export_gguf.sh out $name tmp && tar -czf out/adapter.tgz -C out adapter"""
subprocess.run(["bash", "-c", f"({job}) > job.log 2>&1; echo exit \$? > job.exit"], cwd="/content")
PY
fi

# The kernel is busy, but files can still be read.
state=""
while [ -z "$state" ]; do
	sleep 60
	if colab sessions | grep -q "No active sessions"; then
		echo "Colab ended the session" >&2
		exit 1
	fi
	colab download -s "$s" /content/job.log "$out/job.log" >/dev/null 2>&1 || continue
	tr '\r' '\n' < "$out/job.log" | grep . | tail -n 1 | cut -c1-150
	if colab download -s "$s" /content/job.exit "$out/job.exit" >/dev/null 2>&1; then
		state=$(cat "$out/job.exit")
		rm "$out/job.exit"
	fi
done

case $state in
"exit 0") ;;
*) echo "the job failed, see $out/job.log; release the GPU with: colab stop -s $s" >&2; exit 1 ;;
esac
for f in Modelfile adapter.tgz; do colab download -s "$s" "/content/out/$f" "$out/$f"; done

# Colab cannot serve a file of gigabytes, so fetch it in parts. The folder is named
# after the checksum: running again fetches only the missing parts.
run <<PY
import subprocess
subprocess.run("""cd /content/out && sha256sum $name.gguf > gguf.sha256 && mkdir -p parts \
&& rm -f parts/* && split -b 100M -d $name.gguf parts/ && ls parts > parts.txt""", shell=True, check=True)
PY
for f in gguf.sha256 parts.txt; do colab download -s "$s" "/content/out/$f" "$out/$f"; done
parts="$out/parts-$(cut -c1-12 "$out/gguf.sha256")"
mkdir -p "$parts"
while read -r part; do
	for try in 1 2 3; do
		[ ! -s "$parts/$part" ] || break
		colab download -s "$s" "/content/out/parts/$part" "$parts/$part.tmp" </dev/null && mv "$parts/$part.tmp" "$parts/$part" || sleep 5
	done
done < "$out/parts.txt"
(while read -r part; do cat "$parts/$part"; done < "$out/parts.txt") > "$out/$name.gguf"
(cd "$out" && sha256sum -c gguf.sha256)
rm -r "$parts"
[ -n "${KEEP:-}" ] || colab stop -s "$s"
echo "next: cd $out && ollama create $name -f Modelfile"
