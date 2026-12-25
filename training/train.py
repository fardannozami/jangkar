"""Fine-tune Qwen3 with 4-bit QLoRA. Made for the 16 GB T4 that Colab gives away.

    python training/train.py --data data/ --out out/

Writes the LoRA adapter to out/adapter. With --merge it writes the merged model instead.
Run it again with the same data and --out to continue after a disconnect.
The prompt is built exactly as Ollama builds it at inference (see export_gguf.sh).
"""
import argparse
import hashlib
import json
import os
import random

import torch
from peft import LoraConfig, PeftModel, get_peft_model, prepare_model_for_kbit_training
from transformers import (AutoModelForCausalLM, AutoTokenizer, BitsAndBytesConfig,
                          Trainer, TrainingArguments)
from transformers.trainer_utils import get_last_checkpoint

p = argparse.ArgumentParser()
p.add_argument("--data", default="data")
p.add_argument("--out", required=True)
p.add_argument("--model", default="Qwen/Qwen3-4B")
p.add_argument("--epochs", type=float, default=1)
p.add_argument("--max-len", type=int, default=3072)
p.add_argument("--max-val", type=int, default=48, help="validation examples per evaluation")
p.add_argument("--max-steps", type=int, default=-1, help="stop early, for a smoke test")
p.add_argument("--merge", action="store_true",
               help="do not train: merge out/adapter into the 16-bit model")
p.add_argument("--merged", help="folder for the merged model, default out/merged")
args = p.parse_args()

SEED = 3407
random.seed(SEED)
torch.manual_seed(SEED)
adapter, merged = os.path.join(args.out, "adapter"), args.merged or os.path.join(args.out, "merged")
tok = AutoTokenizer.from_pretrained(args.model)


def load(name):
    """Loss covers only the answer and its end token, never the provisions."""
    rows, dropped = [], 0
    with open(os.path.join(args.data, name), encoding="utf-8") as f:
        for line in f:
            m = json.loads(line)["messages"]
            prompt = tok.apply_chat_template(m[:-1], tokenize=False, add_generation_prompt=True,
                                             enable_thinking=False)
            assert prompt.endswith("<|im_start|>assistant\n<think>\n\n</think>\n\n")
            head = tok(prompt, add_special_tokens=False)["input_ids"]
            tail = tok(m[-1]["content"] + "<|im_end|>", add_special_tokens=False)["input_ids"]
            if len(head) + len(tail) > args.max_len:
                dropped += 1  # cutting would remove the answer
                continue
            rows.append({"input_ids": head + tail, "labels": [-100] * len(head) + tail})
    print(f"{name}: {len(rows)} examples, longest {max(len(r['input_ids']) for r in rows)} tokens, dropped {dropped}")
    return rows


def collate(batch):
    n = max(len(r["input_ids"]) for r in batch)
    pad = lambda key, value: torch.tensor([r[key] + [value] * (n - len(r[key])) for r in batch])
    ids = pad("input_ids", tok.pad_token_id)
    mask = torch.tensor([[1] * len(r["input_ids"]) + [0] * (n - len(r["input_ids"])) for r in batch])
    return {"input_ids": ids, "attention_mask": mask, "labels": pad("labels", -100)}


def checkpoint_dir():
    """One folder per dataset and model. Otherwise a run on new data would resume
    from the finished checkpoint of the old data and train nothing."""
    digest = hashlib.sha256(f"{args.model} {args.epochs} {args.max_steps} {args.max_len}".encode())
    for name in ("train.jsonl", "val.jsonl"):
        with open(os.path.join(args.data, name), "rb") as f:
            digest.update(f.read())
    return os.path.join(args.out, "checkpoints", digest.hexdigest()[:12])


if args.merge:
    # On the GPU: 8 GB of weights plus a merge does not fit in Colab's 12 GB of RAM.
    base = AutoModelForCausalLM.from_pretrained(args.model, dtype=torch.float16, low_cpu_mem_usage=True,
                                                device_map={"": 0} if torch.cuda.is_available() else "cpu")
    PeftModel.from_pretrained(base, adapter).merge_and_unload().save_pretrained(merged, max_shard_size="2GB")
    tok.save_pretrained(merged)
    print("merged model in", merged)
else:
    checkpoints = checkpoint_dir()
    train, val = load("train.jsonl"), load("val.jsonl")
    val = random.sample(val, min(args.max_val, len(val)))
    bf16 = torch.cuda.is_bf16_supported()
    model = AutoModelForCausalLM.from_pretrained(
        args.model, device_map={"": 0}, attn_implementation="sdpa",
        quantization_config=BitsAndBytesConfig(
            load_in_4bit=True, bnb_4bit_quant_type="nf4", bnb_4bit_use_double_quant=True,
            bnb_4bit_compute_dtype=torch.bfloat16 if bf16 else torch.float16))
    model = prepare_model_for_kbit_training(
        model, gradient_checkpointing_kwargs={"use_reentrant": False})
    model = get_peft_model(model, LoraConfig(
        r=16, lora_alpha=16, lora_dropout=0, bias="none", task_type="CAUSAL_LM",
        target_modules=["q_proj", "k_proj", "v_proj", "o_proj", "gate_proj", "up_proj", "down_proj"]))
    model.config.use_cache = False
    model.print_trainable_parameters()
    trainer = Trainer(model=model, train_dataset=train, eval_dataset=val, data_collator=collate,
                      args=TrainingArguments(
                          output_dir=checkpoints,
                          per_device_train_batch_size=1, gradient_accumulation_steps=8,
                          per_device_eval_batch_size=1, prediction_loss_only=True,
                          num_train_epochs=args.epochs, max_steps=args.max_steps,
                          learning_rate=2e-4, lr_scheduler_type="linear", warmup_ratio=0.05,
                          optim="adamw_8bit", bf16=bf16, fp16=not bf16,
                          gradient_checkpointing=True,
                          gradient_checkpointing_kwargs={"use_reentrant": False},
                          logging_steps=5, eval_strategy="epoch", save_strategy="steps", save_steps=10,
                          save_total_limit=2, remove_unused_columns=False, report_to="none",
                          seed=SEED))
    resume = get_last_checkpoint(checkpoints) if os.path.isdir(checkpoints) else None
    print("resuming from", resume) if resume else print("before:", trainer.evaluate())
    trainer.train(resume_from_checkpoint=resume)
    print("after:", trainer.evaluate())
    print(f"peak VRAM: {torch.cuda.max_memory_allocated() / 2**30:.2f} GB")
    model.save_pretrained(adapter)
    print("adapter in", adapter)
