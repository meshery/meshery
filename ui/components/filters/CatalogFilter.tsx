import { iconMedium } from '../../css/icons.styles';
import { OutlinedVisibilityOnIcon, OutlinedVisibilityOffIcon, Button } from '@sistent/sistent';

type CatalogFilterProps = {
  catalogVisibility: boolean;
  handleCatalogVisibility: () => void;
  hideCatalog?: boolean;
  classes: { btnText: string };
};

function CatalogFilter({
  catalogVisibility,
  handleCatalogVisibility,
  hideCatalog,
  classes,
}: CatalogFilterProps) {
  return (
    <>
      {!hideCatalog && ( // In application we  don't have catalog, hence this check
        <Button
          style={{ alignItems: 'center' }}
          size="large"
          onClick={handleCatalogVisibility}
          variant="contained"
          color="primary"
        >
          {catalogVisibility ? (
            <OutlinedVisibilityOnIcon style={iconMedium} />
          ) : (
            <OutlinedVisibilityOffIcon style={iconMedium} />
          )}
          <span className={classes.btnText} style={{ marginLeft: '4px' }}>
            {' '}
            Catalog
          </span>
        </Button>
      )}
    </>
  );
}

export default CatalogFilter;
