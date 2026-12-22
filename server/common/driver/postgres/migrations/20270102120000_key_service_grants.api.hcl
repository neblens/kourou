path "<mount>/keys/<key>" { capabilities = ["read"] }
path "<mount>/datakey/wrapped/<key>" { capabilities = ["update"] }
path "<mount>/encrypt/<key>" { capabilities = ["update"] }
path "<mount>/decrypt/<key>" { capabilities = ["update"] }
