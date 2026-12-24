# Fine-tuning

**The fine-tuning has not been run.** There is no fine-tuned model and there are no
results yet. The service uses the stock `qwen3:4b`; the notebook tunes the
smaller `Qwen3-1.7B`, which does much worse untuned (see the evaluation in `README.md`). The dataset generator is tested;
the notebook was checked against the documentation and source of its pinned libraries,
but not executed on a GPU.

The goal is behaviour, not knowledge: answer only from the given provisions, quote them
verbatim, ignore distractors and refuse when nothing answers the question.

## 1. Generate the dataset

```sh
go run ./cmd/jangkar dataset -manifest corpus/manifest.json -val "UU 17 Tahun 2008" -out data/
```

This writes `data/train.jsonl` and `data/val.jsonl`. Regulations named in `-val` appear
only in the validation file. Questions close to `eval/golden.jsonl` are dropped. The same
seed gives the same files, and generation fails if an answer does not pass the citation
verifier. Read a sample before training: the questions come from templates.

A regulation and its amendments share wording. Hold them out together
(`-val "A,B"`) when the validation loss should say something about unseen text.

## 2. Train

Open `finetune.ipynb` in Colab on a T4, add `HF_TOKEN` (write access) to Colab Secrets,
put both files in `MyDrive/jangkar/data/`, set `HF_REPO` to your own account and run all
cells. The notebook stops if the loss mask covers anything but the answer.

It uploads a LoRA adapter and a Q4_K_M GGUF. It also uploads `template` and `params`,
which make Ollama send exactly the prompt format used in training.

## 3. Run it in Ollama

```sh
docker compose exec ollama ollama pull hf.co/<user>/jangkar-qwen3-1.7b-GGUF:Q4_K_M
```

Then set `CHAT_MODEL` in `.env` to that full name.

## 4. Compare with the base model

Use the same database and golden set, and change only the chat model:

```sh
CHAT_MODEL=qwen3:1.7b go run ./cmd/jangkar eval -out base.json
CHAT_MODEL=hf.co/<user>/jangkar-qwen3-1.7b-GGUF:Q4_K_M go run ./cmd/jangkar eval -out tuned.json
```

Compare citation accuracy, answer rate and refusal accuracy. Recall@k is a property of
retrieval and must be equal in both. Adopt the fine-tuned model only if citation accuracy
improves and refusal accuracy does not drop.
