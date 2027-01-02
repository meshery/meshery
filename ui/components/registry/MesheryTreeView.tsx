import React, { useEffect, useLayoutEffect, useState, useRef, useCallback } from 'react';
import {
  IconButton,
  FormControlLabel,
  Switch,
  CircularProgress,
  Typography,
  InfoOutlinedIcon,
} from '@sistent/sistent';
import {
  MODELS,
  COMPONENTS,
  RELATIONSHIPS,
  REGISTRANTS,
  CONNECTIONS,
} from '../../constants/navigator';
import SearchBar from '@/utils/custom-search';
import debounce from '@/utils/debounce';
import { useWindowDimensions } from '@/utils/dimension';
import { getFilteredDataForDetailsComponent } from './helper';
import { CustomTextTooltip } from '@/components/meshery-mesh-interface/PatternService/CustomTextTooltip';
import _ from 'lodash';
import CollapseAllIcon from '@/assets/icons/CollapseAll';
import ExpandAllIcon from '@/assets/icons/ExpandAll';
import { useTheme } from '@/theme';
import { JustifyAndAlignCenter, MesheryTreeViewWrapper } from './MeshModel.style';
import { useRegistryRouter } from './hooks';
import MesheryTreeViewModel from './MesheryTreeViewModel';
import MesheryTreeViewRegistrants from './MesheryTreeViewRegistrants';
import ComponentTree from './ComponentTree';
import RelationshipTree from './RelationshipTree';
import ConnectionDefinitionTree from './ConnectionDefinitionTree';

type MesheryTreeViewProps = {
  data: any[];
  view: string;
  setSearchText: (_value: string | null) => void;
  searchText: string | null;
  setPage: React.Dispatch<React.SetStateAction<{ [key: string]: number }>>;
  checked: boolean;
  setChecked: React.Dispatch<React.SetStateAction<boolean>>;
  setShowDetailsData: React.Dispatch<React.SetStateAction<{ type: string; data: any }>>;
  showDetailsData: { type: string; data: any };
  setResourcesDetail: React.Dispatch<React.SetStateAction<any[]>>;
  setModelsFilters: React.Dispatch<React.SetStateAction<{ page: number }>>;
  lastItemRef: Record<string, React.MutableRefObject<any>>;
  isFetching: Record<string, boolean>;
  isLoading: Record<string, boolean>;
  externalSelectedItemUUID?: string | null;
  isModalMode?: boolean;
};

const MesheryTreeView = React.memo(
  ({
    data,
    view,
    setSearchText,
    searchText,
    setPage,
    checked,
    setChecked,
    setShowDetailsData,
    showDetailsData,
    setResourcesDetail,
    setModelsFilters,
    lastItemRef,
    isFetching,
    isLoading,
    externalSelectedItemUUID = null,
    isModalMode = false, //(disables URL updates)
  }: MesheryTreeViewProps) => {
    const { handleUpdateSelectedRoute, selectedItemUUID: routerSelectedItemUUID } =
      useRegistryRouter();
    const theme = useTheme();

    const selectedItemUUID = externalSelectedItemUUID || routerSelectedItemUUID;
    const [expanded, setExpanded] = React.useState<string[]>([]);
    const [selected, setSelected] = React.useState<string[]>([]);
    const { width } = useWindowDimensions();
    const [isSearchExpanded, setIsSearchExpanded] = useState(searchText ? true : false);

    // Offsets are keyed by view: every view shares this one component instance,
    // so a single offset would let the last view scrolled decide where the next
    // one lands (scroll Models to 120, scroll Relationships to 40, return to
    // Models and it would restore 40).
    const scrollOffsetsRef = useRef<Record<string, number>>({});
    // The scrollable container is rendered conditionally (it is replaced by the
    // empty/no-result state when there is nothing to list), so hold it in a ref
    // rather than reaching for it with document.querySelector: the query
    // returns null on exactly those renders, and it would also pick the first
    // matching node on the page rather than this component's own.
    const scrollContainerRef = useRef<HTMLDivElement | null>(null);
    // Stable ref so the deep-link useEffect can read showDetailsData without
    // subscribing to it as a dependency (which would cause an infinite loop).
    const showDetailsDataRef = useRef(showDetailsData);
    useEffect(() => {
      showDetailsDataRef.current = showDetailsData;
    }, [showDetailsData]);

    const handleScroll = (scrollingView: string) => (event: React.UIEvent<HTMLDivElement>) => {
      const div = event.target;
      if (div.scrollTop >= div.scrollHeight - div.clientHeight - 1) {
        setPage((prevPage) => ({
          ...prevPage,
          [scrollingView]: Number(prevPage[scrollingView]) + 1,
        }));
      }
      // `!data.length === 0` parsed as `(!data.length) === 0`, comparing a
      // boolean against a number, so it was never true and the offset was never
      // recorded - which in turn left the restore effect below permanently
      // inert. The intent is "remember the offset whenever there is a list".
      // Keyed by `view`, the same key the restore reads. Each renderTree call is
      // guarded by `view === <constant>` and handed that constant, so
      // `scrollingView` is `view` here; using `view` directly means the save and
      // restore cannot drift apart if that ever stops holding.
      if (data.length !== 0) {
        scrollOffsetsRef.current[view] = div.scrollTop;
      }
    };

    // useLayoutEffect, not useEffect: this runs before the browser paints, so the
    // list appears at the restored offset. useEffect would paint at the top first
    // and then jump, which is visible.
    useLayoutEffect(() => {
      const container = scrollContainerRef.current;
      const savedOffset = scrollOffsetsRef.current[view];
      // Compare against undefined explicitly: an offset of 0 is a legitimate
      // saved position, and a truthiness check would silently skip restoring it.
      // (`undefined` rather than `null` because a missing Record key reads as
      // undefined.)
      if (container && savedOffset !== undefined) {
        container.scrollTop = savedOffset;
      }
      // `view` is a dependency in its own right: switching tabs remounts the
      // container, and the offset to restore is that view's, not the last one
      // written.
    }, [data, view]);

    const handleChecked = useCallback(() => {
      setChecked((prevChecked) => !prevChecked);
      setModelsFilters({ page: 0 });
      setResourcesDetail([]);
    }, [setChecked, setModelsFilters, setResourcesDetail]);

    // Expand first level tree
    const expandAll = () => {
      const arr = [];
      data.map((parent) => {
        if (view === RELATIONSHIPS) {
          // Hard coded for relationships
          // parent id will be same as relationships[0].id
          // so we can use that id for expanding first level tree for relationships
          arr.push(parent.relationships[0].id);
        } else if (view === REGISTRANTS) {
          arr.push(parent.id);
          arr.push(`${parent.id}.1`);
        } else {
          arr.push(parent.id);
          parent.versionBasedData.map((child) => {
            arr.push(`${parent.id}.${child.id}`);
            arr.push(`${parent.id}.${child.id}.1`);
          });
        }
      });
      setExpanded(arr);
    };

    const handleSelect = (_event: unknown, nodeIds: string | string[] | null) => {
      if (nodeIds !== null && (Array.isArray(nodeIds) ? nodeIds[0] : nodeIds)) {
        const nodeIdList = Array.isArray(nodeIds) ? nodeIds : [nodeIds];
        const selectedIdArr = nodeIdList[0].split('.');
        let indx = data.findIndex((item) => item.id === selectedIdArr[0]);

        // update route -> not in modal mode
        if (!isModalMode) {
          // Filter object contains current filter applied to data
          // Route will contain filters to support deeplink
          const filter = {
            ...(searchText && { searchText }),
            pagesize: indx + 14,
          };
          handleUpdateSelectedRoute(nodeIdList, filter);
        }
        setSelected(nodeIdList);
      } else {
        setSelected([]);
      }
    };

    const handleToggle = (_event: unknown, nodeIds: string[]) => {
      setExpanded(nodeIds);
    };

    useEffect(() => {
      // No data present then return
      if (data.length === 0) {
        return;
      }

      const selectedIdArr = selectedItemUUID.split('.');
      if (selectedIdArr.length >= 0) {
        // Read showDetailsData via ref — avoids listing it as a dep, which would
        // create an infinite loop (effect writes showDetailsData → dep triggers
        // effect → writes again → ∞).
        if (showDetailsDataRef.current.data.id !== selectedIdArr[selectedIdArr.length - 1]) {
          const newExpanded = selectedIdArr.reduce(
            (acc, id, index) => [...acc, index > 0 ? `${acc[index - 1]}.${id}` : id],
            [],
          );
          if (JSON.stringify(newExpanded) !== JSON.stringify(expanded)) {
            setExpanded(newExpanded);
          }
          if (JSON.stringify([selectedItemUUID]) !== JSON.stringify(selected)) {
            setSelected([selectedItemUUID]);
          }
          const showData = getFilteredDataForDetailsComponent(data, selectedItemUUID);
          // Only update the details panel when the item was found in the top-level data.
          // If showData.data is empty, the selected item is nested (a component or
          // relationship inside a model version). Those cases are handled by
          // VersionedModelComponentTree / VersionedModelRelationshipTree — overwriting
          // with an empty object here would wipe the details panel the onClick just set.
          if (
            Object.keys(showData.data).length > 0 &&
            showData?.data?.id !== showDetailsDataRef.current?.data?.id
          ) {
            setShowDetailsData(showData);
          }
        }
      } else {
        setExpanded([]);
        setSelected([]);
        setShowDetailsData({
          type: '',
          data: {},
        });
      }
      // showDetailsData intentionally omitted — read via showDetailsDataRef to
      // prevent the infinite loop described above.
    }, [selectedItemUUID, data]);

    useEffect(() => {
      const selectedIdArr = selectedItemUUID.split('.');
      if (selectedIdArr.length >= 0) {
        setTimeout(() => {
          requestAnimationFrame(() => {
            const selectedNode = document.querySelector(`[data-id="${selectedItemUUID}"]`);
            if (selectedNode) {
              selectedNode.scrollIntoView({ behavior: 'smooth' });
            }
          });
        }, 1000);
      }
    }, [view]);

    const disabledExpand = () => {
      return view === COMPONENTS || view === CONNECTIONS;
    };

    const renderHeader = (type: string, hasRecords: boolean) => (
      <div
        style={{
          display: 'flex',
          flexDirection: 'row',
          justifyContent: 'space-between',
          borderBottom: '1px solid #d2d3d4',
          width: '100%',
          height: '2.55rem',
        }}
      >
        <div>
          {width < 1370 && isSearchExpanded ? null : (
            <div style={{ display: 'flex', flexDirection: 'row' }}>
              <CustomTextTooltip title="Expand All" placement="top">
                {/* span is added to make sure tooltip is not listening to disabled elements to prevent MUI error */}
                <span>
                  <IconButton
                    aria-label="Expand All"
                    onClick={expandAll}
                    size="large"
                    disableRipple
                    disabled={disabledExpand()}
                  >
                    <ExpandAllIcon height={17} width={17} />
                  </IconButton>
                </span>
              </CustomTextTooltip>

              <CustomTextTooltip title="Collapse All" placement="top">
                <span>
                  <IconButton
                    aria-label="Collapse All"
                    onClick={() => setExpanded([])}
                    style={{ paddingLeft: '0rem' }}
                    size="large"
                    disableRipple
                    disabled={disabledExpand()}
                  >
                    <CollapseAllIcon height={17} width={17} />
                  </IconButton>
                </span>
              </CustomTextTooltip>
              {type === MODELS && (
                <>
                  <FormControlLabel
                    control={
                      <Switch
                        checked={checked}
                        onChange={handleChecked}
                        disabled={!hasRecords && !checked}
                        size="small"
                      />
                    }
                    label="Duplicates"
                    sx={{ marginLeft: '2rem' }}
                  />
                  <CustomTextTooltip
                    placement="right"
                    interactive={true}
                    title={`View all duplicate entries of ${_.toLower(
                      view,
                    )}. Entries with identical name and version attributes are considered duplicates. [Learn More](https://docs.meshery.io/concepts/logical/models#models)`}
                    sx={{ margin: '0rem', padding: '0rem' }}
                  >
                    <IconButton
                      size="small"
                      aria-label="View duplicate entries information"
                      sx={{
                        width: 32,
                        height: 32,
                        mt: 0.5,
                      }}
                    >
                      <InfoOutlinedIcon />
                    </IconButton>
                  </CustomTextTooltip>
                </>
              )}
            </div>
          )}
        </div>
        <div style={{ display: 'flex' }}>
          <SearchBar
            onSearch={debounce((value) => setSearchText(value), 300)}
            expanded={isSearchExpanded}
            setExpanded={setSearchExpand}
            placeholder="Search"
            value={searchText}
            setModelsFilters={setModelsFilters}
          />
        </div>
      </div>
    );

    const setSearchExpand = (isExpand) => {
      if (!isExpand) {
        if (searchText) {
          setSearchText(() => null);
          setResourcesDetail(() => []);
          setPage({
            Models: 0,
            Components: 0,
            Relationships: 0,
            Registrants: 0,
          });
        }
      }
      setIsSearchExpanded(isExpand);
    };

    const renderTree = (treeComponent, type, isLoading) => {
      const hasControlButtons = type === MODELS || type === RELATIONSHIPS;
      const scrollHeight = hasControlButtons ? '70vh' : '100vh';
      return (
        <>
          {renderHeader(type, !!data.length)}
          {data.length === 0 && !searchText ? (
            <JustifyAndAlignCenter style={{ height: '27rem' }}>
              {isLoading ? (
                <CircularProgress sx={{ color: theme.palette.primary.main }} />
              ) : (
                <Typography>No {type.toLowerCase()} found</Typography>
              )}
            </JustifyAndAlignCenter>
          ) : data.length === 0 && searchText ? (
            <JustifyAndAlignCenter style={{ height: '27rem' }}>
              <p>No result found</p>
            </JustifyAndAlignCenter>
          ) : (
            <div
              className="scrollElement"
              ref={scrollContainerRef}
              style={{ overflowY: 'auto', height: scrollHeight }}
              onScroll={handleScroll(type)}
            >
              {treeComponent}
            </div>
          )}
        </>
      );
    };

    return (
      <MesheryTreeViewWrapper style={{ width: '100%', height: '100%' }}>
        {view === MODELS &&
          renderTree(
            <MesheryTreeViewModel
              data={data}
              handleToggle={handleToggle}
              handleSelect={handleSelect}
              expanded={expanded}
              selected={selected}
              setShowDetailsData={setShowDetailsData}
              showDetailsData={showDetailsData}
              lastModelRef={lastItemRef[MODELS]}
              isModelFetching={isFetching[MODELS]}
            />,
            MODELS,
            isLoading[view],
          )}
        {view === REGISTRANTS &&
          renderTree(
            <MesheryTreeViewRegistrants
              data={data}
              handleToggle={handleToggle}
              handleSelect={handleSelect}
              expanded={expanded}
              selected={selected}
              setShowDetailsData={setShowDetailsData}
              showDetailsData={showDetailsData}
              lastRegistrantRef={lastItemRef[REGISTRANTS]}
              isRegistrantFetching={isFetching[REGISTRANTS]}
            />,
            REGISTRANTS,
            isLoading[view],
          )}
        {view === COMPONENTS &&
          renderTree(
            <ComponentTree
              handleToggle={handleToggle}
              handleSelect={handleSelect}
              expanded={expanded}
              selected={selected}
              data={data}
              setExpanded={setExpanded}
              setSelected={setSelected}
              setSearchText={setSearchText}
              setShowDetailsData={setShowDetailsData}
              lastComponentRef={lastItemRef[COMPONENTS]}
              isComponentFetching={isFetching[COMPONENTS]}
            />,
            COMPONENTS,
            isLoading[view],
          )}
        {view === RELATIONSHIPS &&
          renderTree(
            <RelationshipTree
              handleToggle={handleToggle}
              handleSelect={handleSelect}
              expanded={expanded}
              selected={selected}
              data={data}
              setShowDetailsData={setShowDetailsData}
              lastRegistrantRef={lastItemRef[RELATIONSHIPS]}
              isRelationshipFetching={isFetching[RELATIONSHIPS]}
            />,
            RELATIONSHIPS,
            isLoading[view],
          )}
        {view === CONNECTIONS &&
          renderTree(
            <ConnectionDefinitionTree
              handleToggle={handleToggle}
              handleSelect={handleSelect}
              expanded={expanded}
              selected={selected}
              data={data}
              setShowDetailsData={setShowDetailsData}
              lastConnectionRef={lastItemRef[CONNECTIONS]}
              isConnectionFetching={isFetching[CONNECTIONS]}
            />,
            CONNECTIONS,
            isLoading[view],
          )}
      </MesheryTreeViewWrapper>
    );
  },
);
MesheryTreeView.displayName = 'MesheryTreeView';

export default MesheryTreeView;
