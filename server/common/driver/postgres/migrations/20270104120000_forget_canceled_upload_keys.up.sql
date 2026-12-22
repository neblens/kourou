UPDATE api.builds SET data_key = NULL WHERE canceled_at IS NOT NULL AND data_key IS NOT NULL;
