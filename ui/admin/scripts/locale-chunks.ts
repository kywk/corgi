import manifest from '../locales/manifest.json' with { type: 'json' };

/** 每種語言合成一個檔案，選用時只下載一次。預設語言在主程式內，不另外切出。 */
export const localeChunks = {
  codeSplitting: {
    groups: [{
      debugName: 'locale',
      test: /\/locales\/[^/]+\/[^/]+\.json$/,
      name: (id: string) => {
        const tag = id.split('/').at(-2);
        return tag === manifest.default ? null : `locale-${tag}`;
      },
    }],
  },
};
