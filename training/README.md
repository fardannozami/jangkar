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

## Result

Run on 25 December 2026 on a free T4: 398 examples, one epoch, 1 h 44 min, 8.5 GB of VRAM.
Validation loss fell from 0.541 to 0.006. **The tuned model is not used**, because it is worse
on the golden set where it matters:

| | Stock Qwen3 4B | Tuned |
| --- | --- | --- |
| Questions answered | 31 of 32 | 31 of 32 |
| Answers that cite the expected provision | 29 of 31 | 25 of 31 |
| Citations that point to an expected provision | 52% | 81% |
| Unanswerable questions refused | 10 of 10 | 9 of 10 |
| Median / slowest answer | 29 s / 63 s | 23 s / 43 s |

It learned to cite one provision and copy it, like the templates, instead of comparing
several. It also said that the master's responsibility passes to the pilot, which is wrong, and
gave a figure about deck space as the capacity of lifeboats. Both passed the verifier.

The near-zero loss shows that the templates are too easy, so more epochs will not help. Better
data would: questions written by people, answers that need two or more provisions, and refusals
where the provisions are close to the topic but do not answer. None may come from
`eval/golden.jsonl`.
