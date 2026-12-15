ALTER TABLE llm_config
    DROP CONSTRAINT llm_config_reasoning_effort_check,
    ADD CONSTRAINT llm_config_reasoning_effort_check
        CHECK (reasoning_effort IN ('none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent'));
