import sys
import tarfile
import tempfile

from transformers import BertConfig, BertModel

folder = tempfile.mkdtemp()
config = BertConfig(vocab_size=100, hidden_size=32, num_hidden_layers=1, num_attention_heads=2, intermediate_size=37, max_position_embeddings=64)
BertModel(config).save_pretrained(folder)
with tarfile.open(fileobj=sys.stdout.buffer, mode="w|gz") as tar:
    tar.add(folder, arcname=".")
