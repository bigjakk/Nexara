-- The reset links go first: the narrower check would refuse them.
DELETE FROM account_setup_tokens WHERE purpose = 'reset';
ALTER TABLE account_setup_tokens DROP COLUMN IF EXISTS auth_epoch;
ALTER TABLE account_setup_tokens DROP CONSTRAINT IF EXISTS account_setup_tokens_purpose_check;
ALTER TABLE account_setup_tokens ADD CONSTRAINT account_setup_tokens_purpose_check
    CHECK (purpose IN ('invite'));
