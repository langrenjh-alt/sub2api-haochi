"""Produce a reviewed, fail-open change to an existing scheduled reporter."""
from hashlib import sha256
from pathlib import Path
import sys

ORIGINAL = '4f6db8a9c9b72b013f9cf6e567e09ea38f78e41b6ad67ead05d921c221e63c08'


def patched(raw):
    if sha256(raw).hexdigest() != ORIGINAL:
        raise ValueError('unexpected watcher version')
    src = raw.decode()
    old = '    title,body = summary_message(x,state,now,highlights="  \\n".join(highlights))'
    new = '''    digest, urgent = None, False
    try:
        import team5x_digest as digest
        block, urgent = digest.render(now)
        highlights.insert(0, block)
    except Exception:
        digest = None
        print("team5x=unavailable", flush=True)
    ''' + old.strip() + '''
    if urgent:
        title += " · 🔴 9L9 请补号"'''
    receipt = '    print("push="+status+" receipt="+detail,flush=True)'
    record = '''    if digest is not None and status == "accepted":
        try:
            digest.accepted()
            print("team5x=combined", flush=True)
        except OSError:
            print("team5x=receipt_unavailable", flush=True)'''
    if src.count(old) != 1 or src.count(receipt) != 1:
        raise ValueError('unexpected reporting hooks')
    result = src.replace(old, new).replace(receipt, receipt + '\n' + record)
    compile(result, 'watcher.py', 'exec')
    return result


if __name__ == '__main__':
    Path(sys.argv[2]).write_text(patched(Path(sys.argv[1]).read_bytes()))
