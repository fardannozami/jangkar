# Fine-tuning

The goal is behaviour, not knowledge: answer only from the given provisions, quote them
verbatim, ignore distractors and refuse when nothing answers the question.

**[COLAB.md](COLAB.md) is the step-by-step guide** (in Indonesian): browser notebook, Colab CLI
or Colab MCP, on a free T4.

| File | What it does |
| --- | --- |
| `train.py` | 4-bit QLoRA on Qwen3-4B; resumes after a disconnect |
| `export_gguf.sh`, `Modelfile` | Merged model to a Q4_K_M GGUF for Ollama |
| `finetune.ipynb` | Runs both in the browser, with checkpoints in Google Drive |
| `colab.sh` | Runs both on a rented T4 from the terminal |

The dataset comes from `jangkar dataset`. Regulations named in `-val` appear only in the
validation file, questions close to `eval/golden.jsonl` are dropped, the same seed gives the
same files, and generation fails if an answer does not pass the citation verifier. Read a
sample before training: the questions come from templates.

`train.py` computes the loss on the JSON answer only. The empty `<think>` block is part of the
prompt, as it is at inference with `think: false`.
